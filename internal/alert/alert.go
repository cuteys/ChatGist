package alert

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/cuteys/ChatGist/internal/config"
	"github.com/cuteys/ChatGist/internal/telegram"
	"github.com/cuteys/ChatGist/internal/timex"
)

type Details struct {
	Scene       string
	GroupID     string
	GroupTitle  string
	UserID      string
	UserName    string
	MessageID   int64
	Error       error
	Payload     string
	Diagnostics string
}

// Sanitize 把配置里的凭据明文替换成占位符，避免随告警外泄
func Sanitize(cfg *config.Config, text string) string {
	res := text
	for _, secret := range []string{cfg.AIAPIKey, cfg.AIBaseURL, cfg.TelegramBotToken, cfg.SecretTelegramAPIToken} {
		if secret != "" {
			res = strings.ReplaceAll(res, secret, "[REDACTED]")
		}
	}
	return res
}

// BuildText 拼装告警正文，未提供的字段对应行直接省略
func BuildText(cfg *config.Config, d Details, now time.Time) string {
	sanitizedErr := Sanitize(cfg, d.Error.Error())
	errRunes := []rune(sanitizedErr)
	if len(errRunes) > 1500 {
		sanitizedErr = string(errRunes[:1500]) + "...[TRUNCATED]"
	}

	timeStr := now.In(timex.Location()).Format("2006-01-02 15:04:05")

	var sb strings.Builder
	sb.WriteString("🚨 【ChatGist 系统异常告警】\n")
	sb.WriteString(fmt.Sprintf("• 触发场景: %s\n", d.Scene))
	if d.GroupTitle != "" {
		sb.WriteString(fmt.Sprintf("• 发生群组: %s (ID: %s)\n", d.GroupTitle, d.GroupID))
	} else if d.GroupID != "" {
		sb.WriteString(fmt.Sprintf("• 发生群组: ID %s\n", d.GroupID))
	}
	if d.UserName != "" {
		sb.WriteString(fmt.Sprintf("• 触发用户: %s (ID: %s)\n", d.UserName, d.UserID))
	} else if d.UserID != "" {
		sb.WriteString(fmt.Sprintf("• 触发用户: ID %s\n", d.UserID))
	}
	if d.GroupID != "" && d.MessageID > 0 {
		sb.WriteString(fmt.Sprintf("• 目标对话: %s\n", telegram.GetMessageLink(d.GroupID, d.MessageID)))
	}
	if d.Payload != "" {
		sanitizedPayload := Sanitize(cfg, d.Payload)
		pRunes := []rune(sanitizedPayload)
		if len(pRunes) > 300 {
			sanitizedPayload = string(pRunes[:300]) + "..."
		}
		sb.WriteString(fmt.Sprintf("• 请求内容: %s\n", sanitizedPayload))
	}
	if d.Diagnostics != "" {
		sb.WriteString(fmt.Sprintf("• 请求负载: %s\n", d.Diagnostics))
	}
	sb.WriteString(fmt.Sprintf("• 发生时间: %s (北京时间)\n\n", timeStr))
	sb.WriteString("📋 错误信息与堆栈:\n```\n")
	sb.WriteString(sanitizedErr)
	sb.WriteString("\n```")
	return sb.String()
}

// Notify 把脱敏后的系统异常只推到超级管理员私信
func Notify(cfg *config.Config, tg *telegram.Client, d Details) {
	if len(cfg.AdminUserIDs) == 0 || d.Error == nil {
		return
	}

	text := BuildText(cfg, d, time.Now())
	for _, adminIDStr := range cfg.AdminUserIDs {
		adminIDStr = strings.TrimSpace(adminIDStr)
		if adminIDStr == "" {
			continue
		}
		adminID, err := strconv.ParseInt(adminIDStr, 10, 64)
		if err != nil {
			continue
		}
		if _, sendErr := tg.SendMessage(adminID, text, "Markdown", 0, nil); sendErr != nil {
			// Markdown 解析失败时降级为纯文本
			_, _ = tg.SendMessage(adminID, text, "", 0, nil)
		}
	}
}
