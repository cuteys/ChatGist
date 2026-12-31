package ai

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/cuteys/ChatGist/internal/config"
	openai "github.com/sashabaranov/go-openai"
)

func TestSummaryNotice(t *testing.T) {
	cases := []struct {
		index, total int
		quoteNotice  string
		want         string
	}{
		{1, 1, "总结群聊今日聊天记录", "总结群聊今日聊天记录"},
		{1, 3, "总结群聊今日聊天记录", "【分段 1/3】\n总结群聊今日聊天记录"},
		{2, 5, "", "【分段 2/5】\n"},
	}
	for _, c := range cases {
		if got := summaryNotice(c.index, c.total, c.quoteNotice); got != c.want {
			t.Errorf("summaryNotice(%d, %d, %q)=%q want %q", c.index, c.total, c.quoteNotice, got, c.want)
		}
	}
}

func TestIsReasoningModel(t *testing.T) {
	cases := map[string]bool{
		"o1-preview":             true,
		"o3-mini":                true,
		"deepseek-thinking":      true,
		"qwen3-r1":               true,
		"gemini-2.5-pro":         false,
		"cirkumstellar/deepseek": false,
		"":                       false,
	}
	for model, want := range cases {
		if got := isReasoningModel(model); got != want {
			t.Errorf("isReasoningModel(%q)=%v want %v", model, got, want)
		}
	}
}

func TestBuildChatRequestEffortBranch(t *testing.T) {
	messages := []openai.ChatCompletionMessage{{Role: openai.ChatMessageRoleSystem, Content: "sys"}}

	plain := buildChatRequest("gemini-2.5-pro", messages, "none", false)
	if plain.MaxTokens != maxOutputTokens || plain.MaxCompletionTokens != 0 || plain.ReasoningEffort != "" {
		t.Errorf("effort none on plain model: tokens=%d completion=%d effort=%q",
			plain.MaxTokens, plain.MaxCompletionTokens, plain.ReasoningEffort)
	}

	withEffort := buildChatRequest("gemini-2.5-pro", messages, "high", false)
	if withEffort.MaxCompletionTokens != maxOutputTokens || withEffort.MaxTokens != 0 || withEffort.ReasoningEffort != "high" {
		t.Errorf("effort high: tokens=%d completion=%d effort=%q",
			withEffort.MaxTokens, withEffort.MaxCompletionTokens, withEffort.ReasoningEffort)
	}

	reasoning := buildChatRequest("o3-mini", messages, "none", true)
	if reasoning.MaxCompletionTokens != maxOutputTokens || reasoning.MaxTokens != 0 || reasoning.ReasoningEffort != "" {
		t.Errorf("reasoning model with effort none: tokens=%d completion=%d effort=%q",
			reasoning.MaxTokens, reasoning.MaxCompletionTokens, reasoning.ReasoningEffort)
	}

	if !plain.Stream || plain.Model != "gemini-2.5-pro" {
		t.Errorf("request base fields wrong: stream=%v model=%q", plain.Stream, plain.Model)
	}
}

func TestBuildChatMessages(t *testing.T) {
	parts := []openai.ChatMessagePart{{Type: openai.ChatMessagePartTypeText, Text: "历史"}}

	two := buildChatMessages("sys", parts, "   ")
	if len(two) != 2 {
		t.Fatalf("blank question: expected 2 messages, got %d", len(two))
	}
	if two[0].Role != openai.ChatMessageRoleSystem || two[1].Role != openai.ChatMessageRoleUser {
		t.Errorf("unexpected roles: %q %q", two[0].Role, two[1].Role)
	}

	three := buildChatMessages("sys", parts, "问一句")
	if len(three) != 3 {
		t.Fatalf("with question: expected 3 messages, got %d", len(three))
	}
	if three[2].Content != "问一句" {
		t.Errorf("last message content=%q want 问一句", three[2].Content)
	}
}

func TestContentFilterFatal(t *testing.T) {
	if contentFilterFatal(nil) != nil {
		t.Error("nil error should not be fatal")
	}
	if err := contentFilterFatal(errors.New("upstream content_filter blocked")); err == nil || !strings.Contains(err.Error(), "CONTENT_FILTER_TRIGGERED") {
		t.Errorf("content_filter error not wrapped: %v", err)
	}
	if err := contentFilterFatal(errors.New("safety policy violation")); err == nil || !strings.Contains(err.Error(), "CONTENT_FILTER_TRIGGERED") {
		t.Errorf("safety error not wrapped: %v", err)
	}
	if contentFilterFatal(errors.New("timeout")) != nil {
		t.Error("timeout misclassified as content filter")
	}
}

func TestSleepBeforeRetryStopsOnCanceledContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	start := time.Now()
	if sleepBeforeRetry(ctx) {
		t.Fatal("expected false for canceled context")
	}
	if elapsed := time.Since(start); elapsed > 200*time.Millisecond {
		t.Fatalf("canceled sleep waited %v", elapsed)
	}
}

func TestGetReasoningLadder(t *testing.T) {
	cases := []struct {
		effort   string
		fallback bool
		want     string
	}{
		{"", false, "medium"},
		{"high", false, "high"},
		{"weird", false, "medium"},
		{"high", true, "high,medium,low,none"},
		{"medium", true, "medium,low,none"},
		{"low", true, "low,none"},
		{"none", true, "none"},
		{"weird", true, "medium,low,none"},
	}
	for _, c := range cases {
		client := &Client{cfg: &config.Config{ReasoningEffort: c.effort, ReasoningFallback: c.fallback}}
		if got := strings.Join(client.getReasoningLadder(), ","); got != c.want {
			t.Errorf("effort=%q fallback=%v: got %q want %q", c.effort, c.fallback, got, c.want)
		}
	}
}

func newStubClient(t *testing.T, handler http.HandlerFunc, cfg config.Config) *Client {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	cfg.AIAPIKey = "test-key"
	cfg.AIBaseURL = srv.URL
	return New(&cfg)
}

func TestCallChatModelStreamsContent(t *testing.T) {
	client := newStubClient(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: {\"id\":\"1\",\"object\":\"chat.completion.chunk\",\"created\":1,\"model\":\"m\",\"choices\":[{\"index\":0,\"delta\":{\"content\":\"你好\"},\"finish_reason\":null}]}\n\n")
		_, _ = io.WriteString(w, "data: {\"id\":\"1\",\"object\":\"chat.completion.chunk\",\"created\":1,\"model\":\"m\",\"choices\":[{\"index\":0,\"delta\":{\"content\":\"世界\"},\"finish_reason\":null}]}\n\n")
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
	}, config.Config{AIModel: "test-model", ReasoningEffort: "none"})

	got, err := client.CallChatModelWithReasoningRetry(context.Background(), "sys", nil, "")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got != "你好世界" {
		t.Fatalf("got %q want 你好世界", got)
	}
}

func TestCallChatModelContentFilterFinish(t *testing.T) {
	client := newStubClient(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: {\"id\":\"1\",\"object\":\"chat.completion.chunk\",\"created\":1,\"model\":\"m\",\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"content_filter\"}]}\n\n")
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
	}, config.Config{AIModel: "test-model", ReasoningEffort: "none"})

	_, err := client.CallChatModelWithReasoningRetry(context.Background(), "sys", nil, "")
	if err == nil || !strings.Contains(err.Error(), "CONTENT_FILTER_TRIGGERED") {
		t.Fatalf("expected CONTENT_FILTER_TRIGGERED, got %v", err)
	}
}

func TestCallChatModelRetriesNextEffortOnError(t *testing.T) {
	var calls int32
	client := newStubClient(t, func(w http.ResponseWriter, r *http.Request) {
		if atomic.AddInt32(&calls, 1) == 1 {
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = io.WriteString(w, "{\"error\":{\"message\":\"boom\",\"type\":\"server_error\"}}")
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: {\"id\":\"1\",\"object\":\"chat.completion.chunk\",\"created\":1,\"model\":\"m\",\"choices\":[{\"index\":0,\"delta\":{\"content\":\"重试成功\"},\"finish_reason\":null}]}\n\n")
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
	}, config.Config{AIModel: "test-model", ReasoningEffort: "low", ReasoningFallback: true})

	got, err := client.CallChatModelWithReasoningRetry(context.Background(), "sys", nil, "")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got != "重试成功" {
		t.Fatalf("got %q want 重试成功", got)
	}
	if atomic.LoadInt32(&calls) != 2 {
		t.Fatalf("expected 2 attempts, got %d", calls)
	}
}

func TestCallChatModelAbortsOnCanceledContextDuringRetry(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	client := newStubClient(t, func(w http.ResponseWriter, r *http.Request) {
		cancel()
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = io.WriteString(w, "{\"error\":{\"message\":\"boom\",\"type\":\"server_error\"}}")
	}, config.Config{AIModel: "test-model", ReasoningEffort: "low", ReasoningFallback: true})

	start := time.Now()
	_, err := client.CallChatModelWithReasoningRetry(ctx, "sys", nil, "")
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled, got %v", err)
	}
	if elapsed := time.Since(start); elapsed > 500*time.Millisecond {
		t.Fatalf("aborted retry took %v, expected fast return", elapsed)
	}
}

func TestPromptFallbackMethods(t *testing.T) {
	empty := New(&config.Config{})
	if empty.summaryPrompt() != DefaultSystemPromptSummary {
		t.Errorf("summaryPrompt fallback mismatch: %q", empty.summaryPrompt())
	}
	if empty.summaryChunkPrompt() != DefaultSystemPromptSummaryChunk {
		t.Errorf("summaryChunkPrompt fallback mismatch: %q", empty.summaryChunkPrompt())
	}
	if empty.askPrompt() != DefaultSystemPromptAsk {
		t.Errorf("askPrompt fallback mismatch: %q", empty.askPrompt())
	}

	custom := New(&config.Config{
		SystemPromptSummary:      "summary-custom",
		SystemPromptSummaryChunk: "chunk-custom",
		SystemPromptAsk:          "ask-custom",
	})
	if custom.summaryPrompt() != "summary-custom" || custom.summaryChunkPrompt() != "chunk-custom" || custom.askPrompt() != "ask-custom" {
		t.Errorf("custom prompts not honored: %q %q %q", custom.summaryPrompt(), custom.summaryChunkPrompt(), custom.askPrompt())
	}
}

func TestCallChatModelContinuesTruncatedOutput(t *testing.T) {
	var calls int32
	client := newStubClient(t, func(w http.ResponseWriter, r *http.Request) {
		n := atomic.AddInt32(&calls, 1)
		w.Header().Set("Content-Type", "text/event-stream")
		if n == 1 {
			_, _ = io.WriteString(w, "data: {\"id\":\"1\",\"object\":\"chat.completion.chunk\",\"created\":1,\"model\":\"m\",\"choices\":[{\"index\":0,\"delta\":{\"content\":\"第一段\"},\"finish_reason\":null}]}\n\n")
			_, _ = io.WriteString(w, "data: {\"id\":\"1\",\"object\":\"chat.completion.chunk\",\"created\":1,\"model\":\"m\",\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"length\"}]}\n\n")
		} else {
			_, _ = io.WriteString(w, "data: {\"id\":\"2\",\"object\":\"chat.completion.chunk\",\"created\":1,\"model\":\"m\",\"choices\":[{\"index\":0,\"delta\":{\"content\":\"第二段\"},\"finish_reason\":null}]}\n\n")
			_, _ = io.WriteString(w, "data: {\"id\":\"2\",\"object\":\"chat.completion.chunk\",\"created\":1,\"model\":\"m\",\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"stop\"}]}\n\n")
		}
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
	}, config.Config{AIModel: "test-model", ReasoningEffort: "none"})

	got, err := client.CallChatModelWithReasoningRetry(context.Background(), "sys", nil, "总结")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got != "第一段第二段" {
		t.Fatalf("got %q want 第一段第二段", got)
	}
	if atomic.LoadInt32(&calls) != 2 {
		t.Fatalf("expected 2 calls, got %d", calls)
	}
}

func TestCallChatModelFailsWhenContinuationStillTruncated(t *testing.T) {
	var calls int32
	client := newStubClient(t, func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&calls, 1)
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: {\"id\":\"1\",\"object\":\"chat.completion.chunk\",\"created\":1,\"model\":\"m\",\"choices\":[{\"index\":0,\"delta\":{\"content\":\"半截\"},\"finish_reason\":\"length\"}]}\n\n")
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
	}, config.Config{AIModel: "test-model", ReasoningEffort: "none"})

	_, err := client.CallChatModelWithReasoningRetry(context.Background(), "sys", nil, "总结")
	if err == nil || !strings.Contains(err.Error(), "仍被截断") {
		t.Fatalf("expected truncation error, got %v", err)
	}
	if atomic.LoadInt32(&calls) != int32(1+maxContinuations) {
		t.Fatalf("expected %d calls, got %d", 1+maxContinuations, calls)
	}
}

func TestCallChatModelIgnoresSSEKeepAliveComments(t *testing.T) {
	client := newStubClient(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, ": keep-alive\n\n")
		_, _ = io.WriteString(w, ": keep-alive\n\n")
		_, _ = io.WriteString(w, "data: {\"id\":\"1\",\"object\":\"chat.completion.chunk\",\"created\":1,\"model\":\"m\",\"choices\":[{\"index\":0,\"delta\":{\"content\":\"正常\"},\"finish_reason\":null}]}\n\n")
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
	}, config.Config{AIModel: "test-model", ReasoningEffort: "none"})

	got, err := client.CallChatModelWithReasoningRetry(context.Background(), "sys", nil, "")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got != "正常" {
		t.Fatalf("got %q want 正常", got)
	}
}

type streamDoer func(*http.Request) (*http.Response, error)

func (f streamDoer) Do(r *http.Request) (*http.Response, error) { return f(r) }

type streamBody struct {
	io.Reader
	closes int
}

func (b *streamBody) Close() error {
	b.closes++
	return nil
}

type streamCase struct {
	name       string
	replies    []string
	want, fail string
	wait       time.Duration
}

func TestChatStreamAttempts(t *testing.T) {
	chunk := func(text, finish string) string {
		return fmt.Sprintf("data: {\"choices\":[{\"delta\":{\"content\":%q},\"finish_reason\":%q}]}\n\n", text, finish)
	}
	a, b, c := chunk("甲", "length"), chunk("乙", "length"), chunk("丙", "stop")
	const broken = "data: !\n\n"
	const filtered = "CONTENT_FILTER_TRIGGERED: 内容触发安全过滤策略"
	for _, tc := range []streamCase{
		{"empty", []string{"", ""}, "", "AI 请求未返回有效结果", time.Second},
		{"request then empty", []string{"reject", ""}, "", "reject", time.Second},
		{"read then empty", []string{a + broken, ""}, "", "invalid character", time.Second},
		{"cancel during wait", []string{"cancel"}, "", "context canceled", time.Millisecond},
		{"filter before read error", []string{chunk("甲", "content_filter") + broken}, "", filtered, 0},
		{"continue twice", []string{"", a, b, c}, "甲乙丙", "", time.Second},
		{"empty continuation", []string{a, ""}, "", "AI 输出续写 2 次后仍被截断", 0},
		{"request failure", []string{a, "reject"}, "", "续写请求失败: reject", 0},
		{"read failure", []string{a, broken}, "", "续写读取失败: invalid character", 0},
		{"continuation filter", []string{a, chunk("乙", "content_filter")}, "", filtered, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, tc.run)
		})
	}
}

func (tc streamCase) run(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	start, calls := time.Now(), 0
	var body *streamBody
	checkClosed := func() {
		if body != nil && body.closes != 1 {
			t.Errorf("call %d: closed %d times", calls, body.closes)
		}
		body = nil
	}
	cfg := openai.DefaultConfig("")
	cfg.HTTPClient = streamDoer(func(r *http.Request) (*http.Response, error) {
		checkClosed()
		i := calls
		calls++
		if i >= len(tc.replies) {
			t.Fatalf("unexpected call %d", calls)
		}
		if tc.name == "continue twice" {
			checkContinuation(t, r, i, time.Since(start))
		}
		reply := tc.replies[i]
		switch reply {
		case "cancel":
			time.AfterFunc(time.Millisecond, cancel)
			reply = ""
		case "reject":
			return nil, errors.New("reject")
		}
		body = &streamBody{Reader: strings.NewReader(reply + "data: [DONE]\n\n")}
		return &http.Response{StatusCode: http.StatusOK, Body: body}, nil
	})
	client := Client{
		cfg:    &config.Config{AIModel: "m", ReasoningEffort: "low", ReasoningFallback: true},
		client: openai.NewClientWithConfig(cfg),
	}
	got, err := client.CallChatModelWithReasoningRetry(ctx, "sys", nil, "问")
	checkClosed()
	if (err == nil) != (tc.fail == "") || err != nil && !strings.HasPrefix(err.Error(), tc.fail) {
		t.Errorf("error %v, want prefix %q", err, tc.fail)
	}
	if got != tc.want || calls != len(tc.replies) || time.Since(start) != tc.wait {
		t.Fatalf("got %q, err %v, calls %d at %v", got, err, calls, time.Since(start))
	}
}

func checkContinuation(t *testing.T, r *http.Request, i int, elapsed time.Duration) {
	t.Helper()
	var req openai.ChatCompletionRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		t.Fatal(err)
	}
	wantEffort, wantTime := "", time.Second
	if i == 0 {
		wantEffort, wantTime = "low", 0
	}
	if req.ReasoningEffort != wantEffort || elapsed != wantTime {
		t.Errorf("call %d: effort %q at %v", i+1, req.ReasoningEffort, elapsed)
	}
	m := req.Messages
	if i >= 2 && (len(m) != 5 || m[3].Role != "assistant" || m[3].Content != []string{"甲", "甲乙"}[i-2] ||
		m[4].Role != "user" || m[4].Content != continuePrompt) {
		t.Errorf("call %d: messages %+v", i+1, m)
	}
}
