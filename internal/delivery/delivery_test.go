package delivery

import (
	"encoding/json"
	"errors"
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
