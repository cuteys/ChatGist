package cron

import (
	"context"
	"fmt"
	"log"
	"strconv"
	"strings"
	"time"

	"github.com/cuteys/ChatGist/internal/ai"
	"github.com/cuteys/ChatGist/internal/config"
	"github.com/cuteys/ChatGist/internal/format"
	"github.com/cuteys/ChatGist/internal/quota"
	"github.com/cuteys/ChatGist/internal/storage"
	"github.com/cuteys/ChatGist/internal/telegram"
	"github.com/cuteys/ChatGist/internal/whitelist"
)

type Runner struct {
	cfg       *config.Config
	storage   *storage.Storage
	whitelist *whitelist.Manager
	quota     *quota.Manager
	ai        *ai.Client
	tg        *telegram.Client
}

func New(
	cfg *config.Config,
	store *storage.Storage,
	wl *whitelist.Manager,
	q *quota.Manager,
	aiClient *ai.Client,
	tgClient *telegram.Client,
) *Runner {
	return &Runner{
		cfg:       cfg,
		storage:   store,
		whitelist: wl,
		quota:     q,
		ai:        aiClient,
		tg:        tgClient,
	}
}

func (r *Runner) Start(ctx context.Context) {
	if !r.cfg.CronEnabled {
		log.Println("[Cron] Cron scheduler is disabled by config.")
		return
	}

	log.Printf("[Cron] Daily cron scheduler started (target: %02d:00 Beijing Time)...", r.cfg.CronHourBeijing)

	loc, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		loc = time.FixedZone("CST", 8*3600)
	}

	go func() {
		for {
			now := time.Now().In(loc)
			nextRun := time.Date(now.Year(), now.Month(), now.Day(), r.cfg.CronHourBeijing, 0, 0, 0, loc)
			if !now.Before(nextRun) {
				nextRun = nextRun.AddDate(0, 0, 1)
			}

			waitDuration := nextRun.Sub(now)
			log.Printf("[Cron] Next daily summary run at: %s (in %v)", nextRun.Format("2006-01-02 15:04:05"), waitDuration)

			select {
			case <-ctx.Done():
				return
			case <-time.After(waitDuration):
				r.executeDailyTasks(ctx)
			}
		}
	}()

	r.startIdlePatrol(ctx)
}

func (r *Runner) sanitizeSecrets(text string) string {
	res := text
	if r.cfg.AIAPIKey != "" {
		res = strings.ReplaceAll(res, r.cfg.AIAPIKey, "[REDACTED]")
	}
	if r.cfg.AIBaseURL != "" {
		res = strings.ReplaceAll(res, r.cfg.AIBaseURL, "[REDACTED]")
	}
	if r.cfg.TelegramBotToken != "" {
		res = strings.ReplaceAll(res, r.cfg.TelegramBotToken, "[REDACTED]")
	}
	return res
}

func (r *Runner) notifySuperAdminsError(scene, groupID, groupName, diagnostics string, err error) {
	if len(r.cfg.AdminUserIDs) == 0 || err == nil {
		return
	}

	sanitizedErr := r.sanitizeSecrets(err.Error())
	runes := []rune(sanitizedErr)
	if len(runes) > 1500 {
		sanitizedErr = string(runes[:1500]) + "...[TRUNCATED]"
	}

	loc := time.FixedZone("CST", 8*3600)
	timeStr := time.Now().In(loc).Format("2006-01-02 15:04:05")

	diagLine := ""
	if diagnostics != "" {
		diagLine = fmt.Sprintf("• 请求负载: %s\n", diagnostics)
	}

	text := fmt.Sprintf("🚨 【ChatGist 系统异常告警】\n• 触发场景: %s\n• 发生群组: %s (ID: %s)\n%s• 发生时间: %s (北京时间)\n\n📋 错误信息与堆栈:\n```\n%s\n```",
		scene, groupName, groupID, diagLine, timeStr, sanitizedErr)

	for _, adminIDStr := range r.cfg.AdminUserIDs {
		adminIDStr = strings.TrimSpace(adminIDStr)
		if adminIDStr == "" {
			continue
		}
		adminID, parseErr := strconv.ParseInt(adminIDStr, 10, 64)
		if parseErr != nil {
			continue
		}
		_, sendErr := r.tg.SendMessage(adminID, text, "Markdown", 0, nil)
		if sendErr != nil {
			_, _ = r.tg.SendMessage(adminID, text, "", 0, nil)
		}
	}
}

// displayModel 展示用模型名，隐藏路由前缀只留模型本体
func displayModel(model string) string {
	if i := strings.Index(model, "/"); i >= 0 {
		return model[i+1:]
	}
	return model
}

func (r *Runner) sendRichMessage(chatID int64, blocks []format.RichBlock, rawMarkdown string) error {
	chatIDStr := strconv.FormatInt(chatID, 10)

	// 1. 尝试原生 AST blocks 模式
	astReq := telegram.SendRichMessagePayload{
		ChatID: chatIDStr,
		RichMessage: &telegram.RichMessageContent{
			Blocks: blocks,
		},
	}
	if err := r.tg.SendRichMessageRaw(astReq); err == nil {
		return nil
	}

	// 2. 尝试原生 Markdown 模式
	if rawMarkdown != "" {
		mdReq := telegram.SendRichMessagePayload{
			ChatID: chatIDStr,
			RichMessage: &telegram.RichMessageContent{
				Markdown: rawMarkdown,
			},
		}
		if err := r.tg.SendRichMessageRaw(mdReq); err == nil {
			return nil
		}
	}

	// 3. HTML 模式降级
	htmlText := format.RichBlocksToHTML(blocks)
	chunks := telegram.SplitMessage(htmlText, 4000)
	htmlOk := true

	for _, chunk := range chunks {
		_, err := r.tg.SendMessage(chatID, chunk, "HTML", 0, nil)
		if err != nil {
			htmlOk = false
			break
		}
	}
	if htmlOk {
		return nil
	}

	// 4. 纯文本兜底
	plainText := format.RichBlocksToPlainText(blocks)
	plainChunks := telegram.SplitMessage(plainText, 4000)
	for _, chunk := range plainChunks {
		_, _ = r.tg.SendMessage(chatID, chunk, "", 0, nil)
	}
	return nil
}

func (r *Runner) executeDailyTasks(ctx context.Context) {
	log.Println("[Cron] Executing daily scheduled tasks...")

	// 0. 清理两天前的分段摘要，防表膨胀
	nowMilli := time.Now().UnixMilli()
	_ = r.storage.PruneSummarySegments(nowMilli - 48*3600*1000)

	// 1. 遍历白名单群组生成昨日总结
	groups, err := r.whitelist.GetWhitelistedGroups()
	if err == nil && r.cfg.DailySummaryEnabled {
		yesterdayMilli := nowMilli - 24*3600*1000

		for _, g := range groups {
			select {
			case <-ctx.Done():
				return
			default:
			}

			chatID, err := strconv.ParseInt(g.GroupID, 10, 64)
			if err != nil {
				continue
			}

			raw, quoteNotice, err := r.buildDailySummary(ctx, g.GroupID, g.GroupName, yesterdayMilli, nowMilli)
			if err != nil {
				log.Printf("[Cron] Failed to summarize for group %s (%s): %v", g.GroupName, g.GroupID, err)
				continue
			}
			if raw == "" {
				continue // 无分段且24小时内发言不足5条的低活跃群组跳过
			}

			blocks := format.ParseRichMessageResponse(raw)
			blocks = append([]format.RichBlock{
				{
					Type: format.BlockQuote,
					Blocks: []format.RichBlock{
						{Type: format.BlockParagraph, Text: quoteNotice},
					},
				},
			}, blocks...)

			blocks = append(blocks,
				format.RichBlock{Type: format.BlockDivider},
				format.RichBlock{
					Type: format.BlockHeading,
					Size: 6,
					Text: map[string]interface{}{
						"type": "code",
						"text": displayModel(r.cfg.AIModel),
					},
				},
			)

			_ = r.sendRichMessage(chatID, blocks, raw)
			time.Sleep(2 * time.Second) // 群组间发送间隔避让 Telegram API 限速
		}
	}

	if err == nil && !r.cfg.DailySummaryEnabled {
		log.Println("[Cron] Daily summary is disabled by config (SUMMARY_DAILY_ENABLED), skipping summary generation.")
	}

	// 2. 存储容量与过期配额记录清理
	_, _, _ = r.storage.CleanupOldMessagesAndImages(r.cfg.LimitGroupMessages, r.cfg.LimitGroupImages)
	_ = r.quota.CleanOldQuotaRecords()

	log.Println("[Cron] Daily scheduled tasks completed.")
}

// buildDailySummary 汇总冷场增量分段与断点之后的剩余消息，产出日报
// 返回空字符串表示该群当日无需总结
func (r *Runner) buildDailySummary(ctx context.Context, groupID, groupName string, windowStart, windowEnd int64) (string, string, error) {
	cpMsgID, cpTS, err := r.storage.GetSummaryCheckpoint(groupID)
	if err != nil {
		return "", "", err
	}

	if cpMsgID == 0 {
		// 无冷场断点：沿用全量 24h 窗口，内部按片自动分片
		messages, err := r.storage.GetMessagesBetween(groupID, windowStart, windowEnd)
		if err != nil || len(messages) < 5 {
			return "", "", nil
		}
		quoteNotice := fmt.Sprintf("⏰ 【每日定时总结】昨日群聊重点精炼（共 %d 条）", len(messages))
		reqCtx, cancel := context.WithTimeout(ctx, 600*time.Second)
		raw, err := r.ai.SummarizeChatChunked(reqCtx, messages, quoteNotice)
		cancel()
		if err != nil {
			r.notifySuperAdminsError("每日定时总结 (00:00 Cron)", groupID, groupName, ai.CalcDiagnostics(messages).Format(), err)
			return "", "", err
		}
		return raw, quoteNotice, nil
	}

	segments, err := r.storage.GetSummarySegmentsBetween(groupID, windowStart-24*3600*1000, windowEnd)
	if err != nil {
		return "", "", err
	}

	var remainder []*storage.Message
	if cpTS >= windowStart {
		// 断点在窗口内：用（时间戳, 消息ID）元组边界取余量，避免同毫秒消息遗漏
		remainder, err = r.storage.GetMessagesSince(groupID, cpTS, cpMsgID, 1000000)
	} else {
		remainder, err = r.storage.GetMessagesBetween(groupID, windowStart, windowEnd)
	}
	if err != nil {
		return "", "", err
	}

	totalCovered := 0
	for _, seg := range segments {
		totalCovered += seg.MsgCount
	}

	if len(segments) == 0 && len(remainder) < 5 {
		return "", "", nil
	}

	quoteNotice := fmt.Sprintf("⏰ 【每日定时总结】昨日群聊重点精炼（共 %d 条）", totalCovered+len(remainder))

	if len(segments) == 0 {
		// 无既有分段：剩余消息直接走分片管线，小群退回单请求完整排版
		reqCtx, cancel := context.WithTimeout(ctx, 600*time.Second)
		raw, err := r.ai.SummarizeChatChunked(reqCtx, remainder, quoteNotice)
		cancel()
		if err != nil {
			r.notifySuperAdminsError("每日定时总结 (00:00 Cron)", groupID, groupName, ai.CalcDiagnostics(remainder).Format(), err)
			return "", "", err
		}
		r.advanceCheckpointPast(groupID, remainder)
		return raw, quoteNotice, nil
	}

	var digests []string
	var consumedIDs []int64
	for _, seg := range segments {
		digests = append(digests, seg.Summary)
		consumedIDs = append(consumedIDs, seg.ID)
	}

	if len(remainder) > 0 {
		// 剩余消息按片出中间摘要，逐片与断点同事务落库，合并失败次日可重试不丢失
		chunkSize := r.summaryChunkSize()
		chunkCount := (len(remainder) + chunkSize - 1) / chunkSize
		reqCtx, cancel := context.WithTimeout(ctx, 180*time.Second*time.Duration(chunkCount)+60*time.Second)
		var remDigests []string
		for i := 0; i < len(remainder); i += chunkSize {
			end := i + chunkSize
			if end > len(remainder) {
				end = len(remainder)
			}
			part := remainder[i:end]

			// 片间留出间隔，避免连续请求压垮上游网关
			if i > 0 && r.cfg.SummaryChunkInterval > 0 {
				select {
				case <-ctx.Done():
					cancel()
					return "", "", ctx.Err()
				case <-time.After(time.Duration(r.cfg.SummaryChunkInterval) * time.Second):
				}
			}

			remDigests, err = r.ai.SummarizeChunksDigests(reqCtx, part, quoteNotice)
			if err != nil {
				cancel()
				r.notifySuperAdminsError("每日定时总结分段 (00:00 Cron)", groupID, groupName, ai.CalcDiagnostics(remainder).Format(), err)
				return "", "", err
			}

			lastPart := part[len(part)-1]
			seg := &storage.SummarySegment{
				GroupID:   groupID,
				Day:       beijingDate(part[0].TimeStamp),
				MsgCount:  len(part),
				StartTime: part[0].TimeStamp,
				EndTime:   lastPart.TimeStamp,
				Summary:   strings.Join(remDigests, "\n\n---\n\n"),
			}
			if err := r.storage.SaveSummarySegmentWithCheckpoint(seg, lastPart.MessageID, lastPart.TimeStamp); err != nil {
				cancel()
				log.Printf("[Cron] Failed to save remainder segment for %s: %v", groupName, err)
				return "", "", err
			}
			digests = append(digests, seg.Summary)
			consumedIDs = append(consumedIDs, seg.ID)
		}
		cancel()
	}

	reqCtx, cancel := context.WithTimeout(ctx, 180*time.Second)
	raw, err := r.ai.SummarizeDigests(reqCtx, quoteNotice, digests)
	cancel()
	if err != nil {
		r.notifySuperAdminsError("每日定时总结合并 (00:00 Cron)", groupID, groupName, "", err)
		return "", "", err
	}

	// 日报合并成功后才消费分段；失败时分段保留，次日窗口仍可重试
	if err := r.storage.DeleteSummarySegmentsByIDs(consumedIDs); err != nil {
		log.Printf("[Cron] Failed to prune consumed segments for %s: %v", groupID, err)
	}
	return raw, quoteNotice, nil
}

func (r *Runner) advanceCheckpointPast(groupID string, messages []*storage.Message) {
	if len(messages) == 0 {
		return
	}
	last := messages[len(messages)-1]
	if err := r.storage.UpdateSummaryCheckpoint(groupID, last.MessageID, last.TimeStamp); err != nil {
		log.Printf("[Cron] Failed to advance checkpoint for %s: %v", groupID, err)
	}
}
