package delivery

import (
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/cuteys/ChatGist/internal/format"
	"github.com/cuteys/ChatGist/internal/telegram"
)

type sentMessage struct {
	text      string
	parseMode string
	replyTo   int64
	markup    *telegram.InlineKeyboardMarkup
}

type fakeSender struct {
	richCalls    []telegram.SendRichMessagePayload
	richFailures int
	messages     []sentMessage
	msgFailFrom  int
}

func (f *fakeSender) SendRichMessageRaw(payload telegram.SendRichMessagePayload) error {
	f.richCalls = append(f.richCalls, payload)
	if len(f.richCalls) <= f.richFailures {
		return errors.New("rich failed")
	}
	return nil
}

func (f *fakeSender) SendMessage(chatID int64, text string, parseMode string, replyToMessageID int64, markup *telegram.InlineKeyboardMarkup) (*telegram.Message, error) {
	f.messages = append(f.messages, sentMessage{text: text, parseMode: parseMode, replyTo: replyToMessageID, markup: markup})
	if f.msgFailFrom > 0 && len(f.messages) >= f.msgFailFrom {
		return nil, errors.New("send failed")
	}
	return &telegram.Message{}, nil
}

func sampleBlocks() []format.RichBlock {
	return []format.RichBlock{{Type: format.BlockParagraph, Text: "hello"}}
}

func TestSendRichPrefersAST(t *testing.T) {
	sender := &fakeSender{}
	if err := SendRich(sender, 123, sampleBlocks(), "raw", 9, nil); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(sender.richCalls) != 1 || len(sender.messages) != 0 {
		t.Fatalf("expected single AST call, got rich=%d messages=%d", len(sender.richCalls), len(sender.messages))
	}
	if sender.richCalls[0].ReplyParameters == nil || sender.richCalls[0].ReplyParameters.MessageID != 9 {
		t.Errorf("reply parameters not forwarded: %+v", sender.richCalls[0].ReplyParameters)
	}
	if sender.richCalls[0].RichMessage.Blocks == nil {
		t.Errorf("expected blocks in AST payload")
	}
}

func TestSendRichFallsBackToMarkdown(t *testing.T) {
	markup := &telegram.InlineKeyboardMarkup{InlineKeyboard: [][]telegram.InlineKeyboardButton{}}
	for _, tc := range []struct {
		blocks []format.RichBlock
		reply  int64
		markup *telegram.InlineKeyboardMarkup
		want   string
	}{
		{sampleBlocks(), 9, markup, `[{"chat_id":"-42","rich_message":{"blocks":[{"type":"paragraph","text":"hello"}]},"reply_parameters":{"message_id":9},"reply_markup":{"inline_keyboard":[]}},{"chat_id":"-42","rich_message":{"markdown":"raw *md*"},"reply_parameters":{"message_id":9},"reply_markup":{"inline_keyboard":[]}}]`},
		{nil, 0, nil, `[{"chat_id":"-42","rich_message":{"blocks":null}},{"chat_id":"-42","rich_message":{"markdown":"raw *md*"}}]`},
		{[]format.RichBlock{}, -1, nil, `[{"chat_id":"-42","rich_message":{"blocks":[]}},{"chat_id":"-42","rich_message":{"markdown":"raw *md*"}}]`},
	} {
		sender := &fakeSender{richFailures: 1}
		if err := SendRich(sender, -42, tc.blocks, "raw *md*", tc.reply, tc.markup); err != nil {
			t.Fatal(err)
		}
		got, err := json.Marshal(sender.richCalls)
		if err != nil {
			t.Fatal(err)
		}
		if string(got) != tc.want || len(sender.messages) != 0 {
			t.Errorf("reply %d: rich=%s messages=%v", tc.reply, got, sender.messages)
		}
	}
}

func TestSendRichSingleHTMLChunkKeepsMarkup(t *testing.T) {
	sender := &fakeSender{richFailures: 1}
	markup := &telegram.InlineKeyboardMarkup{InlineKeyboard: [][]telegram.InlineKeyboardButton{{{Text: "op", CallbackData: "x"}}}}
	if err := SendRich(sender, 123, sampleBlocks(), "", 77, markup); err != nil {
		t.Fatal(err)
	}
	want := []sentMessage{{"hello", "HTML", 77, markup}}
	if len(sender.richCalls) != 1 || !slices.Equal(sender.messages, want) {
		t.Errorf("rich calls=%d, messages=%+v, want one rich call then %+v", len(sender.richCalls), sender.messages, want)
	}
}

func TestSendRichSinglePlainTextFallback(t *testing.T) {
	sender := &fakeSender{richFailures: 1, msgFailFrom: 1}
	if err := SendRich(sender, 123, sampleBlocks(), "", 0, nil); err != nil {
		t.Fatalf("plain fallback should not return error: %v", err)
	}
	want := []sentMessage{{"hello", "HTML", 0, nil}, {"hello", "", 0, nil}}
	if len(sender.richCalls) != 1 || !slices.Equal(sender.messages, want) {
		t.Errorf("rich calls=%d, messages=%+v, want one rich call then %+v", len(sender.richCalls), sender.messages, want)
	}
}

func TestSendRichChunks(t *testing.T) {
	first, second := strings.Repeat("甲a", 1000), strings.Repeat("b", 4000)
	blocks := []format.RichBlock{{Type: format.BlockParagraph, Text: first + second + "<&"}}
	markup := &telegram.InlineKeyboardMarkup{}
	for _, tc := range []struct {
		raw                 string
		richCalls, failFrom int
		want                []sentMessage
	}{
		{"", 1, 0, []sentMessage{{first, "HTML", 77, nil}, {second, "HTML", 77, nil}, {"&lt;&amp;", "HTML", 77, markup}}},
		{"", 1, 1, []sentMessage{{first, "HTML", 77, nil}, {first, "", 77, nil}, {second, "", 77, nil}, {"<&", "", 77, markup}}},
		{"raw", 2, 2, []sentMessage{
			{first, "HTML", 77, nil}, {second, "HTML", 77, nil},
			{first, "", 77, nil}, {second, "", 77, nil}, {"<&", "", 77, markup},
		}},
	} {
		sender := &fakeSender{richFailures: 2, msgFailFrom: tc.failFrom}
		if err := SendRich(sender, 123, blocks, tc.raw, 77, markup); err != nil {
			t.Fatal(err)
		}
		if len(sender.richCalls) != tc.richCalls || !slices.Equal(sender.messages, tc.want) {
			t.Errorf("failFrom=%d: rich calls=%d, unexpected sequence of %d messages", tc.failFrom, len(sender.richCalls), len(sender.messages))
		}
	}
}

type sendTransport func(*http.Request) (*http.Response, error)

func (fn sendTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	defer req.Body.Close()
	return fn(req)
}

func TestTelegramSendRichPostCount(t *testing.T) {
	const accepted = `{"ok":true,"result":{"message_id":7,"chat":{"id":42},"text":"hello"}}`
	const rejected = `{"ok":false,"error_code":503}`
	const ast = `POST /botFIXTURE_TOKEN/sendRichMessage {"chat_id":"42","rich_message":{"blocks":[{"type":"paragraph","text":"hello"}]}}`
	const markdown = `POST /botFIXTURE_TOKEN/sendRichMessage {"chat_id":"42","rich_message":{"markdown":"hello"}}`
	for _, tc := range []struct {
		name     string
		count503 int
		body503  string
		want     []string
	}{
		{"success", 0, "", []string{ast}},
		{"single conflict", 1, accepted, []string{ast}},
		{"persistent conflict", 4, accepted, []string{ast}},
		{"explicit rejection", 1, rejected, []string{ast, markdown}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls []string
			prev := http.DefaultTransport
			defer func() { http.DefaultTransport = prev }()
			http.DefaultTransport = sendTransport(func(req *http.Request) (*http.Response, error) {
				data, err := io.ReadAll(req.Body)
				if err != nil {
					t.Fatal(err)
				}
				calls = append(calls, req.Method+" "+req.URL.Path+" "+string(data))
				status, body := http.StatusOK, accepted
				if len(calls) <= tc.count503 {
					status, body = http.StatusServiceUnavailable, tc.body503
				}
				return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body))}, nil
			})
			if err := SendRich(telegram.New("FIXTURE_TOKEN"), 42, sampleBlocks(), "hello", 0, nil); err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(calls, tc.want) {
				t.Errorf("got %d requests %q, want %d %q", len(calls), calls, len(tc.want), tc.want)
			}
		})
	}
}

type rejectedSend struct{ fakeSender }

func (s *rejectedSend) SendMessage(chatID int64, text, mode string, reply int64, markup *telegram.InlineKeyboardMarkup) (*telegram.Message, error) {
	if mode == "HTML" {
		return nil, errors.New("https://fixture.invalid/botFIXTURE_TOKEN/sendMessage FIXTURE_BODY")
	}
	return s.fakeSender.SendMessage(chatID, text, mode, reply, markup)
}

type rejectedTransport struct{}

func (rejectedTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	defer req.Body.Close()
	return &http.Response{StatusCode: 429, Body: io.NopCloser(strings.NewReader(`{"ok":false,"error_code":429,"description":"FIXTURE_BODY"}`))}, nil
}

func TestTelegramFallbackLog(t *testing.T) {
	var logs strings.Builder
	prev, writer := http.DefaultTransport, log.Writer()
	http.DefaultTransport = rejectedTransport{}
	log.SetOutput(&logs)
	defer func() { http.DefaultTransport = prev }()
	defer log.SetOutput(writer)

	sender := &rejectedSend{fakeSender{richFailures: 1}}
	if err := SendRich(sender, 123, sampleBlocks(), "", 0, nil); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(sender.messages, []sentMessage{{"hello", "", 0, nil}}) {
		t.Fatalf("unexpected fallback: %v", sender.messages)
	}
	if err := SendRich(telegram.New("FIXTURE_TOKEN"), 123, sampleBlocks(), "", 0, nil); err != nil {
		t.Fatal(err)
	}
	got := logs.String()
	if strings.Contains(got, "FIXTURE") || strings.Contains(got, "https://") || strings.Count(got, "HTML sendMessage failed") != 2 || !strings.Contains(got, "sendMessage api (HTTP 429, code 429)") {
		t.Errorf("unexpected fallback log: %q", got)
	}
}
