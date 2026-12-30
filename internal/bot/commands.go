package bot

import (
	"context"
	"encoding/base64"
	"fmt"
	"html"
	"math"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/cuteys/ChatGist/internal/ai"
	"github.com/cuteys/ChatGist/internal/format"
	"github.com/cuteys/ChatGist/internal/storage"
	"github.com/cuteys/ChatGist/internal/telegram"
)

var summaryArgRegex = regexp.MustCompile(`(?i)^(\d+)(h|小时|d|天|m|分|分钟)?$`)

func isSafetyBlockError(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "safety") || strings.Contains(msg, "blocked") ||
		strings.Contains(msg, "content filter") || strings.Contains(msg, "violation")
}

func isTimeoutError(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "timeout") || strings.Contains(msg, "deadline exceeded") ||
		strings.Contains(msg, "context deadline exceeded") || strings.Contains(msg, "context canceled")
}

// parseSummaryArg 解析 /summary 的条数或时间窗口，错误文案由调用方直接回给群
func parseSummaryArg(arg string) (limitCount int, hours float64, hasHours bool, errText string) {
	limitCount = 50
	if arg == "" {
		return limitCount, 0, false, ""
	}
	match := summaryArgRegex.FindStringSubmatch(arg)
	if len(match) == 0 {
		return 0, 0, false, "⚠️ 请输入有效的时间范围或消息数量，例如：/summary 20 或 /summary 12h"
	}
	num, _ := strconv.Atoi(match[1])
	if num <= 0 {
		return 0, 0, false, "⚠️ 请输入大于 0 的有效数值。"
	}
	switch strings.ToLower(match[2]) {
	case "h", "小时":
		return limitCount, float64(num), true, ""
	case "d", "天":
		return limitCount, float64(num * 24), true, ""
	case "m", "分", "分钟":
		return limitCount, math.Max(0.01, float64(num)/60.0), true, ""
	default:
		return num, 0, false, ""
	}
}

func (b *Bot) handleSummary(msg *telegram.Message) {
	if !isGroupChat(msg.Chat) {
		_, _ = b.tg.SendMessage(msg.Chat.ID, "⚠️ 该指令仅限在已授权的白名单群组中使用。", "", msg.MessageID, nil)
		return
	}

	groupID := strconv.FormatInt(msg.Chat.ID, 10)
	userID := ""
	if msg.From != nil {
		userID = strconv.FormatInt(msg.From.ID, 10)
	}

	parts := strings.Fields(msg.Text)
	var summaryArg string
	if len(parts) > 1 {
		summaryArg = parts[1]
	}

	limitCount, hours, hasHours, argErr := parseSummaryArg(summaryArg)
	if argErr != "" {
		_, _ = b.tg.SendMessage(msg.Chat.ID, argErr, "", msg.MessageID, nil)
		return
	}

	allowed, current, limit, isPrivileged := b.quota.CheckAndIncrementQuota(userID, "summary")
	if !allowed {
		text := fmt.Sprintf("⚠️ 您今日的 /summary 总结次数已达上限（%d/%d 次）。配额将在次日 00:00 自动刷新。", current, limit)
		_, _ = b.tg.SendMessage(msg.Chat.ID, text, "", msg.MessageID, nil)
		return
	}

	noticeNote := ""
	if !isPrivileged {
		if hasHours && hours > 48 {
			hours = 48
			noticeNote = "，普通用户单次上限 48 小时"
		} else if !hasHours && limitCount > 3000 {
			limitCount = 3000
			noticeNote = "，普通用户单次上限 3000 条"
		}
	}

	statusText := "⏳ 正在读取群聊记录并生成总结，请稍候..."
	if noticeNote != "" {
		statusText = fmt.Sprintf("⏳ 已按普通用户上限调整%s，正在生成总结，请稍候...", noticeNote)
	}
	statusMsg, _ := b.tg.SendMessage(msg.Chat.ID, statusText, "", msg.MessageID, nil)

	// 开启异步后台协程处理大模型耗时请求，Context 严格在协程内部管理生命周期
	go func() {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()

		b.tg.StartTypingKeeper(ctx, msg.Chat.ID)

		var messages []*storage.Message
		var err error

		if hasHours {
			since := time.Now().UnixMilli() - int64(hours*3600*1000)
			messages, err = b.storage.GetRecentMessages(groupID, 4000, since)
		} else {
			messages, err = b.storage.GetRecentMessages(groupID, limitCount, 0)
		}

		if err != nil || len(messages) == 0 {
			if statusMsg != nil {
				_ = b.tg.DeleteMessage(msg.Chat.ID, statusMsg.MessageID)
			}
			_, _ = b.tg.SendMessage(msg.Chat.ID, "📋 在指定范围内暂无群聊消息记录，无需总结。", "", msg.MessageID, nil)
			return
		}

		groupTitle := ""
		if msg.Chat != nil && msg.Chat.Title != "" {
			groupTitle = fmt.Sprintf("「%s」", msg.Chat.Title)
		}
		countDesc := fmt.Sprintf("近期 %d 条", len(messages))
		if hasHours {
			countDesc = fmt.Sprintf("最近 %.1f 小时", hours)
		}
		quoteNotice := fmt.Sprintf("总结群聊%s%s聊天记录%s", groupTitle, countDesc, noticeNote)

		// 依据分片数量放宽整体超时：每片约 60-90 秒，另加合并请求与网络余量
		chunkSize := b.cfg.SummaryChunkSize
		if chunkSize <= 0 {
			chunkSize = 300
		}
		chunkCount := (len(messages) + chunkSize - 1) / chunkSize
		totalTimeout := 300*time.Second + time.Duration(chunkCount)*90*time.Second
		ctx, cancel = context.WithTimeout(ctx, totalTimeout)
		defer cancel()

		raw, err := b.ai.SummarizeChatChunked(ctx, messages, quoteNotice)
		if statusMsg != nil {
			_ = b.tg.DeleteMessage(msg.Chat.ID, statusMsg.MessageID)
		}

		if err != nil {
			// 脱敏并将详细堆栈仅推送到管理员私信
			b.notifySuperAdminsError(AdminAlertDetails{
				Scene:       "/summary 群聊概括",
				GroupID:     groupID,
				GroupTitle:  msg.Chat.Title,
				UserID:      userID,
				UserName:    getUserDisplayName(msg.From),
				MessageID:   msg.MessageID,
				Error:       err,
				Payload:     quoteNotice,
				Diagnostics: ai.CalcDiagnostics(messages).Format(),
			})

			// 群聊内彻底脱敏，仅反馈安全友好的提示
			if isSafetyBlockError(err) {
				_, _ = b.tg.SendMessage(msg.Chat.ID, "⚠️ 本期群聊内容涉及敏感或限制级话题，触发了大模型的内容安全审查策略，未能完成总结。", "", msg.MessageID, nil)
			} else if isTimeoutError(err) {
				_, _ = b.tg.SendMessage(msg.Chat.ID, "⚠️ 群聊记录较多或网络波动导致总结超时，请稍后重试或尝试指定较短时间（如 /summary 2h）。", "", msg.MessageID, nil)
			} else {
				_, _ = b.tg.SendMessage(msg.Chat.ID, "概括失败，暂时无法完成请求，请稍后重试。", "", msg.MessageID, nil)
			}
			return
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
					"text": displayModel(b.cfg.AIModel),
				},
			},
		)

		_ = b.sendRichMessage(msg.Chat.ID, blocks, raw, msg.MessageID, nil)
	}()
}

// displayModel 展示用模型名，隐藏路由前缀只留模型本体
func displayModel(model string) string {
	if i := strings.Index(model, "/"); i >= 0 {
		return model[i+1:]
	}
	return model
}

func (b *Bot) handleAsk(msg *telegram.Message) {
	if !isGroupChat(msg.Chat) {
		_, _ = b.tg.SendMessage(msg.Chat.ID, "⚠️ 该指令仅限在已授权的白名单群组中使用。", "", msg.MessageID, nil)
		return
	}

	groupID := strconv.FormatInt(msg.Chat.ID, 10)
	userID := ""
	if msg.From != nil {
		userID = strconv.FormatInt(msg.From.ID, 10)
	}

	parts := strings.SplitN(msg.Text, " ", 2)
	question := ""
	if len(parts) > 1 {
		question = strings.TrimSpace(parts[1])
	}
	if question == "" && msg.ReplyToMessage != nil {
		question = "请分析并解答上面引用的内容"
	}
	if question == "" {
		_, _ = b.tg.SendMessage(msg.Chat.ID, "💡 请提供你的问题，例如：/ask 今天大家主要讨论了什么？", "", msg.MessageID, nil)
		return
	}

	allowed, current, limit, _ := b.quota.CheckAndIncrementQuota(userID, "ask")
	if !allowed {
		text := fmt.Sprintf("⚠️ 您今日的 /ask 提问次数已达上限（%d/%d 次）。配额将在次日 00:00 自动刷新。", current, limit)
		_, _ = b.tg.SendMessage(msg.Chat.ID, text, "", msg.MessageID, nil)
		return
	}

	statusMsg, _ := b.tg.SendMessage(msg.Chat.ID, "⏳ 收到提问，正在分析近期群聊并解答，请稍候...", "", msg.MessageID, nil)

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 300*time.Second)
		defer cancel()

		b.tg.StartTypingKeeper(ctx, msg.Chat.ID)

		var messages []*storage.Message
		var err error
		var anchorMsgID int64
		if msg.ReplyToMessage != nil {
			anchorMsgID = msg.ReplyToMessage.MessageID
			messages, err = b.storage.GetMessagesAround(groupID, msg.ReplyToMessage.MessageID, msg.ReplyToMessage.Date*1000, 50, 50)
		}
		if err != nil || len(messages) == 0 {
			messages, err = b.storage.GetRecentMessages(groupID, 100, 0)
		}
		if err != nil || len(messages) == 0 {
			if statusMsg != nil {
				_ = b.tg.DeleteMessage(msg.Chat.ID, statusMsg.MessageID)
			}
			_, _ = b.tg.SendMessage(msg.Chat.ID, "📋 本群暂无消息记录，无法回答。", "", msg.MessageID, nil)
			return
		}

		contextInfo := fmt.Sprintf("所在群组: %s (ID: %s)\n提问者: %s", msg.Chat.Title, groupID, getUserDisplayName(msg.From))
		if msg.ReplyToMessage != nil {
			repliedLink := telegram.GetMessageLink(groupID, msg.ReplyToMessage.MessageID)
			repliedText := strings.TrimSpace(msg.ReplyToMessage.Text)
			if repliedText == "" {
				repliedText = strings.TrimSpace(msg.ReplyToMessage.Caption)
			}
			contextInfo += fmt.Sprintf("\n【重点引用的消息】\n• 直达链接: %s\n• 发言人: %s\n• 内容: %s",
				repliedLink, getUserDisplayName(msg.ReplyToMessage.From), repliedText)
		}

		raw, err := b.ai.AskChat(ctx, messages, anchorMsgID, question, contextInfo)
		if statusMsg != nil {
			_ = b.tg.DeleteMessage(msg.Chat.ID, statusMsg.MessageID)
		}

		if err != nil {
			b.notifySuperAdminsError(AdminAlertDetails{
				Scene:       "/ask 提问解答",
				GroupID:     groupID,
				GroupTitle:  msg.Chat.Title,
				UserID:      userID,
				UserName:    getUserDisplayName(msg.From),
				MessageID:   msg.MessageID,
				Error:       err,
				Payload:     question,
				Diagnostics: ai.CalcDiagnostics(messages).Format(),
			})

			if isSafetyBlockError(err) {
				_, _ = b.tg.SendMessage(msg.Chat.ID, "⚠️ 该提问或相关聊天内容触发了大模型的内容安全审查策略，暂时无法回答。", "", msg.MessageID, nil)
			} else if isTimeoutError(err) {
				_, _ = b.tg.SendMessage(msg.Chat.ID, "⚠️ 本次提问分析超时，可能因涉及内容较多或网络波动，请稍后重试或缩小提问范围。", "", msg.MessageID, nil)
			} else {
				_, _ = b.tg.SendMessage(msg.Chat.ID, "回答失败，AI 服务暂时无法完成请求，请稍后重试。", "", msg.MessageID, nil)
			}
			return
		}

		blocks := format.ParseRichMessageResponse(raw)
		blocks = append([]format.RichBlock{
			{
				Type: format.BlockQuote,
				Blocks: []format.RichBlock{
					{Type: format.BlockParagraph, Text: fmt.Sprintf("💬 提问：%s", question)},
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
					"text": displayModel(b.cfg.AIModel),
				},
			},
		)

		_ = b.sendRichMessage(msg.Chat.ID, blocks, raw, msg.MessageID, nil)
	}()
}

func (b *Bot) handleQuery(msg *telegram.Message) {
	if !isGroupChat(msg.Chat) {
		_, _ = b.tg.SendMessage(msg.Chat.ID, "⚠️ 该指令仅限在已授权的白名单群组中使用。", "", msg.MessageID, nil)
		return
	}

	groupID := strconv.FormatInt(msg.Chat.ID, 10)
	userID := ""
	if msg.From != nil {
		userID = strconv.FormatInt(msg.From.ID, 10)
	}

	parts := strings.SplitN(msg.Text, " ", 2)
	keyword := ""
	if len(parts) > 1 {
		keyword = strings.TrimSpace(parts[1])
	}
	if keyword == "" {
		_, _ = b.tg.SendMessage(msg.Chat.ID, "🔍 请输入要检索的关键词，例如：/query 教程", "", msg.MessageID, nil)
		return
	}

	allowed, current, limit, _ := b.quota.CheckAndIncrementQuota(userID, "query")
	if !allowed {
		text := fmt.Sprintf("⚠️ 您今日的 /query 检索次数已达上限（%d/%d 次）。配额将在次日 00:00 自动刷新。", current, limit)
		_, _ = b.tg.SendMessage(msg.Chat.ID, text, "", msg.MessageID, nil)
		return
	}

	const pageSize = 6
	page := 1
	results, totalCount, err := b.storage.QueryMessages(groupID, keyword, pageSize, 0)
	if err != nil || totalCount == 0 {
		_, _ = b.tg.SendMessage(msg.Chat.ID, fmt.Sprintf("🔍 未检索到包含关键词「%s」的群聊记录。", html.EscapeString(keyword)), "", msg.MessageID, nil)
		return
	}

	totalPages := int(math.Ceil(float64(totalCount) / float64(pageSize)))
	blocks := format.BuildQueryRichBlocks(keyword, totalCount, results, page, pageSize)
	markup := telegram.GenerateQueryPaginationKeyboard(keyword, page, totalPages)

	_ = b.sendRichMessage(msg.Chat.ID, blocks, "", msg.MessageID, markup)
}

func formatBytes(b int64) string {
	const unit = 1024
	if b < unit {
		return fmt.Sprintf("%d B", b)
	}
	div, exp := int64(unit), 0
	for n := b / unit; n >= unit; n /= unit {
		div *= unit
		exp++
	}
	switch exp {
	case 0:
		return fmt.Sprintf("%.1f KB", float64(b)/float64(div))
	case 1:
		return fmt.Sprintf("%.2f MB", float64(b)/float64(div))
	default:
		return fmt.Sprintf("%.2f GB", float64(b)/float64(div))
	}
}

func (b *Bot) handleStatus(msg *telegram.Message) {
	if isGroupChat(msg.Chat) {
		return
	}

	userID := strconv.FormatInt(msg.Chat.ID, 10)
	isSuper := b.whitelist.IsSuperAdmin(userID)
	isAdmin := b.whitelist.IsAdmin(userID)

	var sb strings.Builder
	sb.WriteString("🤖 机器人运行状态正常\n")

	if isSuper {
		sb.WriteString("👑 身份：系统超级管理员\n")

		// 1. 数据库存储统计
		stats, err := b.storage.GetDatabaseStorageStats()
		if err == nil && stats != nil {
			sb.WriteString("\n💾 数据库存储统计：\n")
			sb.WriteString(fmt.Sprintf("• 数据库总大小：%s\n", formatBytes(stats.TotalBytes)))
			sb.WriteString(fmt.Sprintf("• 数据库总消息：文本 %d 条 | 图片 %d 张\n", stats.TotalTextCount, stats.TotalImageCount))
			sb.WriteString(fmt.Sprintf("• 统计群组总数：%d 个\n", len(stats.GroupStats)))
			sb.WriteString(fmt.Sprintf("• 单群保留上限：文本 %d 条 | 图片 %d 张\n", b.cfg.LimitGroupMessages, b.cfg.LimitGroupImages))

			if len(stats.GroupStats) > 0 {
				sb.WriteString("\n👥 各群组消息与空间明细：\n")
				for idx, g := range stats.GroupStats {
					textCount := g.TotalCount - g.ImageCount
					if textCount < 0 {
						textCount = 0
					}
					groupName := g.GroupName
					if strings.TrimSpace(groupName) == "" {
						groupName = g.GroupID
					}
					sb.WriteString(fmt.Sprintf("%d. 「%s」\n", idx+1, html.EscapeString(groupName)))
					sb.WriteString(fmt.Sprintf("   • 文本消息：%d 条 | 图片：%d 张\n", textCount, g.ImageCount))
					sb.WriteString(fmt.Sprintf("   • 占用空间：%s\n", formatBytes(g.EstimatedBytes)))
				}
			} else {
				sb.WriteString("\n👥 各群组明细：暂无群组消息记录\n")
			}
		}

		// 2. 系统连通性诊断
		aiLatencyText := "未配置"
		if b.cfg.AIAPIKey != "" {
			aiStart := time.Now()
			req, reqErr := http.NewRequestWithContext(context.Background(), "GET", strings.TrimRight(b.cfg.AIBaseURL, "/")+"/models", nil)
			if reqErr != nil {
				aiLatencyText = "配置地址无效"
			} else {
				req.Header.Set("Authorization", "Bearer "+b.cfg.AIAPIKey)
				client := &http.Client{Timeout: 5 * time.Second}
				res, err := client.Do(req)
				aiLatency := time.Since(aiStart).Milliseconds()
				if err == nil {
					_ = res.Body.Close()
					if res.StatusCode == http.StatusOK || res.StatusCode == http.StatusUnauthorized {
						aiLatencyText = fmt.Sprintf("正常 (%dms)", aiLatency)
					} else {
						aiLatencyText = fmt.Sprintf("异常 (%d, %dms)", res.StatusCode, aiLatency)
					}
				} else {
					aiLatencyText = "连接超时/异常"
				}
			}
		}

		sb.WriteString("\n⚡ 系统连通性诊断：\n")
		sb.WriteString(fmt.Sprintf("• AI 接口状态：%s\n", aiLatencyText))

	} else if isAdmin {
		sb.WriteString("🛡️ 身份：数据库管理员\n\n")
		sb.WriteString("⚡ 指令配额：无限制（特权用户）\n")

	} else {
		sb.WriteString("👤 身份：普通用户\n\n")
		quotaStatus, quotaErr := b.quota.GetUserQuotaStatus(userID)
		if quotaErr != nil {
			sb.WriteString("📊 今日使用配额：查询失败\n")
		} else if quotaStatus != nil {
			sb.WriteString(fmt.Sprintf("📊 今日使用配额（次日 00:00 自动刷新）：\n• 总结 (/summary): %d/%d 次\n• 问答 (/ask): %d/%d 次\n• 检索 (/query): %d/%d 次\n",
				quotaStatus.Summary.Current, quotaStatus.Summary.Limit,
				quotaStatus.Ask.Current, quotaStatus.Ask.Limit,
				quotaStatus.Query.Current, quotaStatus.Query.Limit,
			))
		}
	}

	_, _ = b.tg.SendMessage(msg.Chat.ID, sb.String(), "HTML", msg.MessageID, nil)
}

func (b *Bot) handleHelp(msg *telegram.Message) {
	if isGroupChat(msg.Chat) {
		return
	}

	userID := strconv.FormatInt(msg.Chat.ID, 10)
	isSuper := b.whitelist.IsSuperAdmin(userID)

	var sb strings.Builder
	sb.WriteString("📖 <b>ChatGist 智能助手使用指南</b>\n\n")
	sb.WriteString("<b>👥 群聊常规指令：</b>\n")
	sb.WriteString("• <code>/summary [数量/时间]</code>: 总结群聊消息（如 /summary 50 或 /summary 12h）\n")
	sb.WriteString("• <code>/ask [问题]</code>: 基于近期群聊记录进行智能问答\n")
	sb.WriteString("• <code>/query [关键词]</code>: 在群历史消息中检索关键词\n\n")

	sb.WriteString("<b>💬 私聊指令：</b>\n")
	sb.WriteString("• <code>/status</code>: 查看当前状态与每日配额\n")
	sb.WriteString("• <code>/help</code>: 查看指令帮助\n")

	if isSuper {
		sb.WriteString("\n<b>👑 超级管理员专属指令：</b>\n")
		sb.WriteString("• <code>/addgroup [群ID] [群名称]</code>: 授权群组\n")
		sb.WriteString("• <code>/delgroup [群ID]</code>: 移出白名单\n")
		sb.WriteString("• <code>/whitelist</code>: 查看白名单群组\n")
		sb.WriteString("• <code>/addadmin [用户ID] [备注]</code>: 添加管理员\n")
		sb.WriteString("• <code>/deladmin [用户ID]</code>: 移除管理员\n")
		sb.WriteString("• <code>/admins</code>: 查看管理员列表\n")
		sb.WriteString("• <code>/clearmessages [群ID]</code>: 清空群历史消息\n")
		sb.WriteString("• <code>/setcommands</code>: 同步 Telegram 指令菜单\n")
	}

	_, _ = b.tg.SendMessage(msg.Chat.ID, sb.String(), "HTML", msg.MessageID, nil)
}

func isGroupChat(chat *telegram.Chat) bool {
	if chat == nil {
		return false
	}
	return chat.Type == "group" || chat.Type == "supergroup"
}

func getUserDisplayName(u *telegram.User) string {
	if u == nil {
		return "匿名群友"
	}
	parts := []string{u.FirstName, u.LastName}
	var nameParts []string
	for _, p := range parts {
		if strings.TrimSpace(p) != "" {
			nameParts = append(nameParts, strings.TrimSpace(p))
		}
	}
	name := strings.Join(nameParts, " ")
	if name == "" {
		if u.Username != "" {
			name = u.Username
		} else {
			name = "匿名群友"
		}
	}
	return name
}

func (b *Bot) extractImageBase64(photo []telegram.PhotoSize) string {
	if len(photo) == 0 {
		return ""
	}
	const maxBytes = 512 * 1024
	var candidate *telegram.PhotoSize

	for i := len(photo) - 1; i >= 0; i-- {
		p := photo[i]
		if p.FileSize > 0 && p.FileSize <= maxBytes {
			candidate = &p
			break
		}
	}
	if candidate == nil && photo[0].FileSize <= maxBytes {
		candidate = &photo[0]
	}
	if candidate == nil {
		return ""
	}

	fileResp, err := b.tg.GetFile(candidate.FileID)
	if err != nil || fileResp.Result.FilePath == "" {
		return ""
	}

	data, err := b.tg.DownloadFile(fileResp.Result.FilePath)
	if err != nil || len(data) == 0 || len(data) > maxBytes {
		return ""
	}

	mime := "image/jpeg"
	if strings.HasSuffix(strings.ToLower(fileResp.Result.FilePath), ".png") {
		mime = "image/png"
	} else if strings.HasSuffix(strings.ToLower(fileResp.Result.FilePath), ".webp") {
		mime = "image/webp"
	}

	b64 := base64.StdEncoding.EncodeToString(data)
	return fmt.Sprintf("data:%s;base64,%s", mime, b64)
}
