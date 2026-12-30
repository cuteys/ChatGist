package cron

import (
	"context"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/cuteys/ChatGist/internal/ai"
	"github.com/cuteys/ChatGist/internal/storage"
)

// idlePatrolInterval 冷场巡检周期
const idlePatrolInterval = 10 * time.Minute

// startIdlePatrol 启动冷场巡检循环：群聊静默时把积压消息按片增量总结，摊平零点单次请求负载
func (r *Runner) startIdlePatrol(ctx context.Context) {
	if !r.cfg.IdlePatrolEnabled {
		log.Println("[IdlePatrol] Idle patrol is disabled by config.")
		return
	}

	go func() {
		ticker := time.NewTicker(idlePatrolInterval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				r.patrolIdleGroups(ctx)
			}
		}
	}()
}

func (r *Runner) patrolIdleGroups(ctx context.Context) {
	groups, err := r.whitelist.GetWhitelistedGroups()
	if err != nil {
		log.Printf("[IdlePatrol] Failed to list whitelisted groups: %v", err)
		return
	}

	nowMilli := time.Now().UnixMilli()
	idleMilli := int64(r.cfg.SummaryIdleMinutes) * 60 * 1000

	for _, g := range groups {
		select {
		case <-ctx.Done():
			return
		default:
		}

		latestList, err := r.storage.GetRecentMessages(g.GroupID, 1, 0)
		if err != nil || len(latestList) == 0 {
			continue
		}
		latest := latestList[len(latestList)-1]
		if nowMilli-latest.TimeStamp < idleMilli {
			continue // 群里还在说话，不算冷场
		}

		cpMsgID, cpTS, err := r.storage.GetSummaryCheckpoint(g.GroupID)
		if err != nil {
			log.Printf("[IdlePatrol] Failed to read checkpoint for %s: %v", g.GroupID, err)
			continue
		}
		if cpMsgID == 0 {
			// 首次巡检只初始化断点到最新消息，历史消息仍由每日总结兜底覆盖
			if err := r.storage.UpdateSummaryCheckpoint(g.GroupID, latest.MessageID, latest.TimeStamp); err != nil {
				log.Printf("[IdlePatrol] Failed to init checkpoint for %s: %v", g.GroupID, err)
			}
			continue
		}

		count, err := r.storage.CountMessagesSince(g.GroupID, cpTS, cpMsgID)
		if err != nil || count < r.cfg.SummaryIdleMinMessages {
			continue // 积压不足，不值得单独起一次请求
		}

		chunk, err := r.storage.GetMessagesSince(g.GroupID, cpTS, cpMsgID, r.summaryChunkSize())
		if err != nil || len(chunk) == 0 {
			continue
		}

		quoteNotice := fmt.Sprintf("🌙 【冷场增量总结】群聊分段摘要（共 %d 条）", len(chunk))
		reqCtx, cancel := context.WithTimeout(ctx, 180*time.Second)
		digests, err := r.ai.SummarizeChunksDigests(reqCtx, chunk, quoteNotice)
		cancel()
		if err != nil {
			log.Printf("[IdlePatrol] Failed to summarize chunk for %s: %v", g.GroupName, err)
			r.notifySuperAdminsError("冷场增量总结", g.GroupID, g.GroupName, ai.CalcDiagnostics(chunk).Format(), err)
			continue // 断点不推进，下次巡检自动重试
		}

		lastChunk := chunk[len(chunk)-1]
		seg := &storage.SummarySegment{
			GroupID:   g.GroupID,
			Day:       beijingDate(chunk[0].TimeStamp),
			MsgCount:  len(chunk),
			StartTime: chunk[0].TimeStamp,
			EndTime:   lastChunk.TimeStamp,
			Summary:   strings.Join(digests, "\n\n---\n\n"),
		}
		// 分段落库与断点推进在同一事务内，避免「已存分段但断点未推进」导致的重复分段
		if err := r.storage.SaveSummarySegmentWithCheckpoint(seg, lastChunk.MessageID, lastChunk.TimeStamp); err != nil {
			log.Printf("[IdlePatrol] Failed to save segment for %s: %v", g.GroupID, err)
			continue
		}
		log.Printf("[IdlePatrol] Group %s: summarized %d messages (checkpoint -> %s)",
			g.GroupName, len(chunk), time.UnixMilli(lastChunk.TimeStamp).Format("01-02 15:04"))
	}
}

func beijingDate(tsMilli int64) string {
	loc := time.FixedZone("CST", 8*3600)
	return time.UnixMilli(tsMilli).In(loc).Format("2006-01-02")
}

func (r *Runner) summaryChunkSize() int {
	if r.cfg.SummaryChunkSize > 0 {
		return r.cfg.SummaryChunkSize
	}
	return 300
}
