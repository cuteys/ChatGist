package alert

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/cuteys/ChatGist/internal/config"
	"github.com/cuteys/ChatGist/internal/telegram"
)

func TestSanitizeCoversAllSecrets(t *testing.T) {
	cfg := &config.Config{
		AIAPIKey:               "sk-ai-secret",
		AIBaseURL:              "https://ai.internal.example",
		TelegramBotToken:       "123456:bot-token",
		SecretTelegramAPIToken: "secret-api-token",
	}
	text := "key=sk-ai-secret url=https://ai.internal.example bot=123456:bot-token api=secret-api-token"
	got := Sanitize(cfg, text)
	for _, leaked := range []string{"sk-ai-secret", "https://ai.internal.example", "123456:bot-token", "secret-api-token"} {
		if strings.Contains(got, leaked) {
			t.Errorf("secret leaked: %s in %s", leaked, got)
		}
	}
	if strings.Count(got, "[REDACTED]") != 4 {
		t.Errorf("expected 4 redactions, got %d: %s", strings.Count(got, "[REDACTED]"), got)
	}
}

func TestBuildTextBotScene(t *testing.T) {
	cfg := &config.Config{AIAPIKey: "sk-test"}
	now := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	d := Details{
		Scene:       "/summary 群聊概括",
		GroupID:     "-1001234567890",
		GroupTitle:  "测试群",
		UserID:      "42",
		UserName:    "烟烟",
		MessageID:   10,
		Error:       errors.New("upstream boom sk-test"),
		Payload:     "请求内容 sk-test",
		Diagnostics: "msgs=5",
	}
	want := "🚨 【ChatGist 系统异常告警】\n" +
		"• 触发场景: /summary 群聊概括\n" +
		"• 发生群组: 测试群 (ID: -1001234567890)\n" +
		"• 触发用户: 烟烟 (ID: 42)\n" +
		"• 目标对话: " + telegram.GetMessageLink(d.GroupID, d.MessageID) + "\n" +
		"• 请求内容: 请求内容 [REDACTED]\n" +
		"• 请求负载: msgs=5\n" +
		"• 发生时间: 2026-12-30 20:00:00 (北京时间)\n\n" +
		"📋 错误信息与堆栈:\n```\nupstream boom [REDACTED]\n```"
	if got := BuildText(cfg, d, now); got != want {
		t.Fatalf("bot scene text mismatch:\ngot:  %q\nwant: %q", got, want)
	}
}

func TestBuildTextCronScene(t *testing.T) {
	cfg := &config.Config{SecretTelegramAPIToken: "secret-api-token"}
	now := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	d := Details{
		Scene:       "每日定时总结 (00:00 Cron)",
		GroupID:     "-1009876543210",
		GroupTitle:  "测试群",
		Error:       errors.New("timeout secret-api-token"),
		Diagnostics: "msgs=200",
	}
	want := "🚨 【ChatGist 系统异常告警】\n" +
		"• 触发场景: 每日定时总结 (00:00 Cron)\n" +
		"• 发生群组: 测试群 (ID: -1009876543210)\n" +
		"• 请求负载: msgs=200\n" +
		"• 发生时间: 2026-12-30 20:00:00 (北京时间)\n\n" +
		"📋 错误信息与堆栈:\n```\ntimeout [REDACTED]\n```"
	if got := BuildText(cfg, d, now); got != want {
		t.Fatalf("cron scene text mismatch:\ngot:  %q\nwant: %q", got, want)
	}
}

func TestBuildTextEmptyGroupNameFallsBackToID(t *testing.T) {
	cfg := &config.Config{}
	now := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	d := Details{Scene: "s", GroupID: "-100123", Error: errors.New("e")}
	got := BuildText(cfg, d, now)
	if !strings.Contains(got, "• 发生群组: ID -100123\n") {
		t.Fatalf("expected id only group line, got: %q", got)
	}
}
