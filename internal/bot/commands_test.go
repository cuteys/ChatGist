package bot

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"math"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"testing"
	"testing/synctest"

	"github.com/cuteys/ChatGist/internal/config"
	"github.com/cuteys/ChatGist/internal/quota"
	"github.com/cuteys/ChatGist/internal/storage"

	"github.com/cuteys/ChatGist/internal/telegram"
	"github.com/cuteys/ChatGist/internal/whitelist"
)

func TestCommandArg(t *testing.T) {
	for _, tc := range []struct{ text, want string }{
		{"", ""},
		{"/ask", ""},
		{"/query   	", ""},
		{"/ask	问题", ""},
		{"/query	甲 乙", "乙"},
		{"/ask   甲  乙	丙　", "甲  乙	丙"},
	} {
		if got := commandArg(tc.text); got != tc.want {
			t.Errorf("commandArg(%q) = %q, want %q", tc.text, got, tc.want)
		}
	}
}

func TestGroupCommandIDs(t *testing.T) {
	var b Bot
	for _, tc := range []struct {
		kind string
		from *telegram.User
		want string
	}{
		{"group", nil, ""},
		{"supergroup", &telegram.User{ID: 42}, "42"},
	} {
		msg := &telegram.Message{Chat: &telegram.Chat{Type: tc.kind, ID: -10042}, From: tc.from}
		group, user, ok := b.groupCommandIDs(msg)
		if !ok || group != "-10042" || user != tc.want {
			t.Errorf("%s: got (%q, %q, %v), want (-10042, %q, true)", tc.kind, group, user, ok, tc.want)
		}
	}
}

func TestParseSummaryArg(t *testing.T) {
	const (
		rangeErr = "⚠️ 请输入有效的时间范围或消息数量，例如：/summary 20 或 /summary 12h"
		zeroErr  = "⚠️ 请输入大于 0 的有效数值。"
	)
	cases := []struct {
		arg      string
		limit    int
		hours    float64
		hasHours bool
		wantErr  string
	}{
		{"", 50, 0, false, ""},
		{"20", 20, 0, false, ""},
		{"12h", 50, 12, true, ""},
		{"2d", 50, 48, true, ""},
		{"30分钟", 50, 0.5, true, ""},
		{"abc", 0, 0, false, rangeErr},
		{"-3", 0, 0, false, rangeErr},
		{"0", 0, 0, false, zeroErr},
	}
	for _, c := range cases {
		limit, hours, hasHours, errText := parseSummaryArg(c.arg)
		if errText != c.wantErr {
			t.Errorf("arg %q: errText=%q want %q", c.arg, errText, c.wantErr)
			continue
		}
		if c.wantErr != "" {
			continue
		}
		if limit != c.limit || hasHours != c.hasHours || math.Abs(hours-c.hours) > 1e-9 {
			t.Errorf("arg %q: got limit=%d hours=%v hasHours=%v, want limit=%d hours=%v hasHours=%v",
				c.arg, limit, hours, hasHours, c.limit, c.hours, c.hasHours)
		}
	}
}

type replyRecorder struct {
	requests []string
}

func (r *replyRecorder) RoundTrip(req *http.Request) (*http.Response, error) {
	defer req.Body.Close()
	body, err := io.ReadAll(req.Body)
	if err != nil {
		return nil, err
	}
	// 输入状态由独立协程发送，不参与回复顺序判定。
	if req.URL.Path != "/botfixture/sendChatAction" {
		r.requests = append(r.requests, req.Method+" "+req.URL.Path+" "+string(body))
	}
	return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(`{"ok":true,"result":{"message_id":701}}`))}, nil
}

func TestCommandReplies(t *testing.T) {
	for _, tc := range []struct {
		text string
		chat telegram.Chat
		id   int64
		want string
	}{
		{"/summary", telegram.Chat{ID: 42, Type: "private"}, 99,
			`POST /botfixture/sendMessage {"chat_id":42,"reply_parameters":{"message_id":99},"text":"⚠️ 该指令仅限在已授权的白名单群组中使用。"}`},
		{"/addgroup", telegram.Chat{ID: 42, Type: "private"}, 99,
			`POST /botfixture/sendMessage {"chat_id":42,"parse_mode":"HTML","reply_parameters":{"message_id":99},"text":"⚠️ 请指定群组 ID，例如：\u003ccode\u003e/addgroup -100123456789 测试群\u003c/code\u003e"}`},
		{"/start", telegram.Chat{ID: 42, Type: "private"}, 0,
			`POST /botfixture/sendMessage {"chat_id":42,"text":"👋 你好！欢迎使用 ChatGist 群聊智能助手！\n将我添加到群组并设为管理员即可开始使用，发送 /help 可查看完整指南。"}`},
		{"/ask x", telegram.Chat{ID: -10042, Type: "supergroup"}, 99,
			`POST /botfixture/sendMessage {"chat_id":-10042,"reply_parameters":{"message_id":99},"text":"⏳ 收到提问，正在分析近期群聊并解答，请稍候..."}
POST /botfixture/deleteMessage {"chat_id":-10042,"message_id":701}
POST /botfixture/sendMessage {"chat_id":-10042,"reply_parameters":{"message_id":99},"text":"📋 本群暂无消息记录，无法回答。"}`},
	} {
		t.Run(tc.text, func(t *testing.T) {
			var recorder replyRecorder
			prev := http.DefaultTransport
			http.DefaultTransport = &recorder
			defer func() { http.DefaultTransport = prev }()

			synctest.Test(t, func(t *testing.T) {
				s, err := storage.New(t.TempDir() + "/test.db")
				if err != nil {
					t.Fatal(err)
				}
				defer s.Close()
				cfg := &config.Config{AdminUserIDs: []string{"42"}}
				wl := whitelist.New(cfg, s)
				if err := wl.AddGroup("-10042", "test", "42"); err != nil {
					t.Fatal(err)
				}
				b := New(cfg, s, wl, quota.New(cfg, s, wl), nil, telegram.New("fixture"))
				msg := &telegram.Message{MessageID: tc.id, Chat: &tc.chat, From: &telegram.User{ID: 42}, Text: tc.text}
				b.ProcessUpdate(&telegram.Update{UpdateID: 11, Message: msg})
				synctest.Wait()
			})
			if got := strings.Join(recorder.requests, "\n"); got != tc.want {
				t.Errorf("got:\n%s\nwant:\n%s", got, tc.want)
			}
		})
	}
}

func TestQueryPagination(t *testing.T) {
	synctest.Test(t, testQueryPagination)
}

func testQueryPagination(t *testing.T) {
	var recorder replyRecorder
	prev := http.DefaultTransport
	http.DefaultTransport = &recorder
	defer func() { http.DefaultTransport = prev }()

	s, err := storage.New(t.TempDir() + "/test.db")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	cfg := &config.Config{LimitQuery: 2}
	wl := whitelist.New(cfg, s)
	if err := wl.AddGroup("-10042", "test", "42"); err != nil {
		t.Fatal(err)
	}
	for i := range 7 {
		id := strconv.Itoa(i)
		if err := s.SaveMessage(&storage.Message{ID: id, GroupID: "-10042", TimeStamp: int64(i), Content: "a:b:" + id}); err != nil {
			t.Fatal(err)
		}
	}
	b := New(cfg, s, wl, quota.New(cfg, s, wl), nil, telegram.New("fixture"))
	msg := &telegram.Message{Chat: &telegram.Chat{ID: -10042, Type: "group"}, MessageID: 99, From: &telegram.User{ID: 7}, Text: "/query a:b:"}
	b.handleQuery(msg)
	if got := recorder.requests; len(got) != 1 || !strings.HasPrefix(got[0], "POST /botfixture/sendRichMessage ") ||
		strings.Count(got[0], `"text":"a:b:`) != 6 {
		t.Fatalf("first page: %v", recorder.requests)
	}
	for _, tc := range []struct {
		data, page, callback string
		rows                 int
	}{
		{"qp:2:a:b:", "【2】", "qp:1:a:b:", 1},
		{"qp:99:a:b:", "【2】", "qp:1:a:b:", 0},
		{"qp:bad:", "【1】", "qp:2:", 6},
		{"qp:1:none", "", "", 0},
		{"qp:1", "", "", 0},
	} {
		recorder.requests = nil
		b.handleCallbackQuery(&telegram.CallbackQuery{ID: "q", Data: tc.data, Message: msg, From: msg.From})
		got := recorder.requests
		if len(got) == 0 || got[0] != `POST /botfixture/answerCallbackQuery {"callback_query_id":"q"}` {
			t.Fatalf("%s: missing acknowledgement: %v", tc.data, got)
		}
		if tc.page == "" {
			if len(got) != 1 {
				t.Errorf("%s: unexpected edit: %v", tc.data, got)
			}
			continue
		}
		if len(got) != 2 || !strings.HasPrefix(got[1], `POST /botfixture/editRichMessage {"chat_id":"-10042","message_id":99,`) ||
			!strings.Contains(got[1], tc.page) || !strings.Contains(got[1], `"callback_data":"`+tc.callback+`"`) ||
			strings.Count(got[1], `"text":"a:b:`) != tc.rows {
			t.Errorf("%s: unexpected page: %v", tc.data, got)
		}
	}
	if n, err := s.GetUsageCount("7", b.quota.GetTodayDateString(), "query"); err != nil || n != 1 {
		t.Fatalf("query quota: %d, %v", n, err)
	}
	recorder.requests = nil
	msg.Text = "/query none"
	b.handleQuery(msg)
	if got := recorder.requests; len(got) != 1 || !strings.Contains(got[0], "未检索到包含关键词「none」的群聊记录。") {
		t.Errorf("empty query result: %v", got)
	}
}

type menuTransport struct {
	replyRecorder
	scopes []string
	fail   bool
	cancel context.CancelFunc
}

func (m *menuTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.URL.Path == "/botFIXTURE_TOKEN/sendMessage" {
		return m.replyRecorder.RoundTrip(r)
	}
	defer r.Body.Close()
	response := func(status int, body string) (*http.Response, error) {
		return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body))}, nil
	}
	switch r.URL.Path {
	case "/botFIXTURE_TOKEN/setMyCommands":
		var payload struct{ Scope telegram.BotCommandScope }
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			return nil, err
		}
		scope := payload.Scope.Type
		if scope == "chat" {
			scope += ":" + payload.Scope.ChatID.(string)
		}
		m.scopes = append(m.scopes, scope)
		if !m.fail {
			return response(200, `{"ok":true,"result":true}`)
		}
		switch scope {
		case "all_group_chats":
			return nil, errors.New("FIXTURE_TRANSPORT")
		case "all_private_chats":
			return response(502, "FIXTURE_BODY")
		default:
			return response(403, `{"ok":false,"error_code":403,"description":"FIXTURE_DESCRIPTION"}`)
		}
	case "/botFIXTURE_TOKEN/deleteWebhook":
		return nil, errors.New("FIXTURE_DELETE")
	case "/botFIXTURE_TOKEN/getUpdates":
		m.cancel()
		return response(502, "FIXTURE_UPDATES")
	default:
		panic("unexpected Telegram request")
	}
}

func TestTelegramMenuErrors(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, err := storage.New(t.TempDir() + "/test.db")
		if err != nil {
			t.Fatal(err)
		}
		defer s.Close()
		cfg := &config.Config{AdminUserIDs: []string{"987654321"}}
		b := New(cfg, s, whitelist.New(cfg, s), nil, nil, telegram.New("FIXTURE_TOKEN"))
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		transport := &menuTransport{fail: true, cancel: cancel}
		var logs strings.Builder
		prev, writer := http.DefaultTransport, log.Writer()
		http.DefaultTransport = transport
		log.SetOutput(&logs)
		defer func() { http.DefaultTransport = prev }()
		defer log.SetOutput(writer)

		msg := &telegram.Message{MessageID: 99, Chat: &telegram.Chat{ID: -10042, Type: "supergroup"}, From: &telegram.User{ID: 987654321}, Text: "/setcommands"}
		wantScopes := []string{"all_group_chats", "all_private_chats", "chat:987654321"}
		for i, want := range []string{"❌ 同步指令菜单失败，请稍后重试。", "✅ 已向 Telegram 成功同步分域指令菜单！"} {
			transport.fail = i == 0
			transport.scopes = nil
			b.ProcessUpdate(&telegram.Update{UpdateID: int64(i + 1), Message: msg})
			if !slices.Equal(transport.scopes, wantScopes) || len(transport.requests) != i+1 {
				t.Fatalf("scopes=%v replies=%d", transport.scopes, len(transport.requests))
			}
			if got := transport.requests[i]; got != `POST /botFIXTURE_TOKEN/sendMessage {"chat_id":-10042,"reply_parameters":{"message_id":99},"text":"`+want+`"}` {
				t.Errorf("unexpected menu reply: %s", got)
			}
		}
		if !strings.Contains(logs.String(), "setMyCommands") {
			t.Error("missing menu failure log")
		}
		transport.fail = true
		if err := b.Start(ctx); err != nil {
			t.Fatal(err)
		}
		for _, want := range []string{"group commands: telegram setMyCommands transport", "private commands: telegram setMyCommands response (HTTP 502)", "admin commands: telegram setMyCommands api (HTTP 403, code 403)", "deleteWebhook transport", "getUpdates response (HTTP 502)"} {
			if !strings.Contains(logs.String(), want) {
				t.Errorf("missing log %q", want)
			}
		}
		for _, unsafe := range []string{"FIXTURE", "api.telegram.org", "987654321"} {
			if strings.Contains(logs.String(), unsafe) {
				t.Errorf("unsafe log contains %s", unsafe)
			}
		}
	})
}
