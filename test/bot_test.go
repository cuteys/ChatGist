package test

import (
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/cuteys/ChatGist/internal/ai"
	"github.com/cuteys/ChatGist/internal/bot"
	"github.com/cuteys/ChatGist/internal/config"
	"github.com/cuteys/ChatGist/internal/format"
	"github.com/cuteys/ChatGist/internal/quota"
	"github.com/cuteys/ChatGist/internal/storage"
	"github.com/cuteys/ChatGist/internal/telegram"
	"github.com/cuteys/ChatGist/internal/whitelist"
)

func newTestEnv(t *testing.T) (*storage.Storage, *whitelist.Manager, *quota.Manager, *config.Config) {
	t.Helper()
	store, err := storage.New(filepath.Join(t.TempDir(), "sqlite.db"))
	if err != nil {
		t.Fatalf("Failed to init storage: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })

	cfg := &config.Config{
		AdminUserIDs: []string{"10001"},
		LimitSummary: 5,
		LimitAsk:     5,
		LimitQuery:   20,
	}
	wl := whitelist.New(cfg, store)
	q := quota.New(cfg, store, wl)
	return store, wl, q, cfg
}

func TestWhitelistGroupLifecycle(t *testing.T) {
	_, wl, _, _ := newTestEnv(t)

	if wl.IsGroupWhitelisted("-100999") {
		t.Errorf("Group -100999 should not be whitelisted initially")
	}
	if err := wl.AddGroup("-100999", "TestGroup", "10001"); err != nil {
		t.Fatalf("AddGroup failed: %v", err)
	}
	if !wl.IsGroupWhitelisted("-100999") {
		t.Errorf("Group -100999 should now be whitelisted")
	}
}

func TestAdminPermissionLifecycle(t *testing.T) {
	_, wl, _, _ := newTestEnv(t)

	if !wl.IsSuperAdmin("10001") {
		t.Errorf("User 10001 should be super admin")
	}
	if wl.IsAdmin("20002") {
		t.Errorf("User 20002 should not be admin initially")
	}
	if err := wl.AddAdmin("20002", "SubAdmin", "10001"); err != nil {
		t.Fatalf("AddAdmin failed: %v", err)
	}
	if !wl.IsAdmin("20002") {
		t.Errorf("User 20002 should now be admin")
	}
}

func TestQuotaLimits(t *testing.T) {
	_, _, q, _ := newTestEnv(t)

	allowed, _, _, priv := q.CheckAndIncrementQuota("10001", "summary")
	if !allowed || !priv {
		t.Errorf("Super admin should have unlimited quota")
	}

	for i := 1; i <= 5; i++ {
		allowed, curr, _, _ := q.CheckAndIncrementQuota("30003", "summary")
		if !allowed || curr != i {
			t.Errorf("Attempt %d should be allowed, curr=%d", i, curr)
		}
	}
	allowed, curr, limit, _ := q.CheckAndIncrementQuota("30003", "summary")
	if allowed {
		t.Errorf("6th attempt should be rejected, limit=%d, curr=%d", limit, curr)
	}
}

func TestMessageIngestAndQuery(t *testing.T) {
	store, _, _, _ := newTestEnv(t)

	now := time.Now().UnixMilli()
	msg1 := &storage.Message{
		ID:          "-100999_1",
		GroupID:     "-100999",
		TimeStamp:   now,
		UserName:    "Alice",
		Content:     "Hello world this is a test message",
		MessageID:   1,
		GroupName:   "TestGroup",
		MessageTime: "2026-10-07 10:00:00",
	}
	if err := store.SaveMessage(msg1); err != nil {
		t.Fatalf("SaveMessage failed: %v", err)
	}

	res, count, err := store.QueryMessages("-100999", "test", 10, 0)
	if err != nil || count != 1 || len(res) != 1 {
		t.Errorf("QueryMessages failed: count=%d, len=%d, err=%v", count, len(res), err)
	}
}

func TestUpdateDeduplication(t *testing.T) {
	store, _, _, _ := newTestEnv(t)

	if store.IsDuplicateUpdate(12345) {
		t.Errorf("Update 12345 should not be duplicate initially")
	}
	if !store.IsDuplicateUpdate(12345) {
		t.Errorf("Update 12345 should be duplicate on second check")
	}
}

func TestEditedMessageReplacesRecord(t *testing.T) {
	store, wl, q, cfg := newTestEnv(t)

	if err := wl.AddGroup("-100999", "TestGroup", "10001"); err != nil {
		t.Fatalf("AddGroup failed: %v", err)
	}

	now := time.Now().UnixMilli()
	if err := store.SaveMessage(&storage.Message{
		ID:          "-100999_1",
		GroupID:     "-100999",
		TimeStamp:   now,
		UserName:    "Alice",
		Content:     "Hello world this is a test message",
		MessageID:   1,
		GroupName:   "TestGroup",
		MessageTime: "2026-10-07 10:00:00",
	}); err != nil {
		t.Fatalf("SaveMessage failed: %v", err)
	}

	b := bot.New(cfg, store, wl, q, nil, nil)
	b.ProcessUpdate(&telegram.Update{
		UpdateID: 20001,
		EditedMessage: &telegram.Message{
			MessageID: 1,
			Date:      now / 1000,
			Chat:      &telegram.Chat{ID: -100999, Type: "supergroup", Title: "TestGroup"},
			From:      &telegram.User{ID: 30003, FirstName: "Alice"},
			Text:      "Edited message content without old keyword",
		},
	})

	_, oldCount, err := store.QueryMessages("-100999", "test", 10, 0)
	if err != nil || oldCount != 0 {
		t.Errorf("Expected old keyword count=0 after edit, got %d (err=%v)", oldCount, err)
	}
	editedRes, newCount, err := store.QueryMessages("-100999", "Edited", 10, 0)
	if err != nil || newCount != 1 || len(editedRes) != 1 {
		t.Errorf("Expected new keyword count=1 after edit, got %d (err=%v)", newCount, err)
	}

	b.ProcessUpdate(&telegram.Update{
		UpdateID: 20002,
		EditedMessage: &telegram.Message{
			MessageID: 1,
			Date:      now / 1000,
			Chat:      &telegram.Chat{ID: -100999, Type: "supergroup", Title: "TestGroup"},
			From:      &telegram.User{ID: 30003, FirstName: "Alice"},
			Text:      "/summary 50",
		},
	})
	_, stillCount, err := store.QueryMessages("-100999", "Edited", 10, 0)
	if err != nil || stillCount != 1 {
		t.Errorf("Slash command edit should be ignored, expected count=1, got %d (err=%v)", stillCount, err)
	}
}

func TestMessagesAroundWindow(t *testing.T) {
	store, _, _, _ := newTestEnv(t)

	now := time.Now().UnixMilli()
	for i := 1; i <= 10; i++ {
		if err := store.SaveMessage(&storage.Message{
			ID:          fmt.Sprintf("-100999_%d", i),
			GroupID:     "-100999",
			TimeStamp:   now + int64(i*1000),
			UserName:    "Bob",
			Content:     "Msg",
			MessageID:   int64(i),
			GroupName:   "TestGroup",
			MessageTime: "2026-10-07 10:00:00",
		}); err != nil {
			t.Fatalf("SaveMessage %d failed: %v", i, err)
		}
	}

	around, err := store.GetMessagesAround("-100999", 5, 0, 2, 3)
	if err != nil || len(around) != 6 {
		t.Fatalf("Expected 6 messages (2 before + target #5 + 3 after), got %d (err=%v)", len(around), err)
	}
	if around[0].MessageID != 3 || around[2].MessageID != 5 || around[5].MessageID != 8 {
		t.Errorf("Unexpected around window IDs: first=%d, target=%d, last=%d", around[0].MessageID, around[2].MessageID, around[5].MessageID)
	}
}

func TestMarkdownToBlocksHTML(t *testing.T) {
	md := `# 讨论摘要
> 核心观点：大家讨论了技术架构

- [x] 任务完成
- [ ] 待办跟进

详细请看 [引用](https://t.me/c/123/456)`

	blocks := format.AggregateMarkdownToRichBlocks(md)
	if len(blocks) < 3 {
		t.Errorf("Expected at least 3 blocks, got %d", len(blocks))
	}

	if html := format.RichBlocksToHTML(blocks); html == "" {
		t.Errorf("RichBlocksToHTML returned empty string")
	}

	if superscript := telegram.ToSuperscript(12); superscript != "¹²" {
		t.Errorf("Expected ¹², got %s", superscript)
	}
}

func TestDetailsBlockParsing(t *testing.T) {
	detailsMd := `<details>
<summary>议题一：架构方案</summary>

| 模块 | 职责 |
| :--- | :--- |
| Bot | 调度与路由 |
| AI | 大模型推理 |

- [x] 协程生命周期已修复
</details>`
	detailBlocks := format.AggregateMarkdownToRichBlocks(detailsMd)
	if len(detailBlocks) == 0 || detailBlocks[0].Type != format.BlockDetails {
		t.Errorf("Expected BlockDetails, got %v", detailBlocks)
	}
	if detailHtml := format.RichBlocksToHTML(detailBlocks); detailHtml == "" {
		t.Errorf("Expected non-empty HTML for details")
	}
}

func TestPaginationKeyboard(t *testing.T) {
	kb := telegram.GenerateQueryPaginationKeyboard("部署", 1, 3)
	if kb == nil || len(kb.InlineKeyboard) != 2 {
		t.Errorf("Expected 2 rows of pagination keyboard, got %v", kb)
	}
}

func TestHistoryPartsCompactionAndDiagnostics(t *testing.T) {
	aiClient := ai.New(&config.Config{})
	sampleMsgs := []*storage.Message{
		{GroupID: "-100999", MessageID: 1, UserName: "Alice", Content: "First text", TimeStamp: 1700000000000},
		{GroupID: "-100999", MessageID: 2, UserName: "Bob", Content: "image: data:image/svg+xml;base64,PHN2Zy%2B\ntwitter:card: summary", TimeStamp: 1700000005000},
		{GroupID: "-100999", MessageID: 3, UserName: "Carol", Content: "Photo caption\ndata:image/jpeg;base64,AAAA\ntrailing note", TimeStamp: 1700000010000},
	}
	parts := aiClient.BuildChatHistoryParts(sampleMsgs)
	if len(parts) != 3 {
		t.Errorf("Expected 3 compacted parts (text, image_url, text), got %d", len(parts))
	}
	if len(parts) > 1 && (parts[1].ImageURL == nil || parts[1].ImageURL.URL != "data:image/jpeg;base64,AAAA") {
		t.Errorf("Expected clean image URL without trailing text, got %+v", parts[1].ImageURL)
	}
	diag := ai.CalcDiagnostics(sampleMsgs)
	if diag.MessageCount != 3 || diag.ImageCount != 1 {
		t.Errorf("Unexpected diagnostics: %+v", diag)
	}
}
