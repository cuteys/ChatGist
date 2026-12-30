package delivery

import (
	"errors"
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
	richCalls []telegram.SendRichMessagePayload
	richFail  bool
	messages  []sentMessage
	msgFail   bool
}

func (f *fakeSender) SendRichMessageRaw(payload telegram.SendRichMessagePayload) error {
	f.richCalls = append(f.richCalls, payload)
	if f.richFail {
		return errors.New("rich failed")
	}
	return nil
}

func (f *fakeSender) SendMessage(chatID int64, text string, parseMode string, replyToMessageID int64, markup *telegram.InlineKeyboardMarkup) (*telegram.Message, error) {
	f.messages = append(f.messages, sentMessage{text: text, parseMode: parseMode, replyTo: replyToMessageID, markup: markup})
	if f.msgFail {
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
	sender := &fakeSender{richFail: true}
	if err := SendRich(sender, 123, sampleBlocks(), "raw markdown", 0, nil); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(sender.richCalls) != 2 {
		t.Fatalf("expected AST then markdown call, got %d", len(sender.richCalls))
	}
	if sender.richCalls[1].RichMessage.Markdown != "raw markdown" {
		t.Errorf("markdown payload mismatch: %+v", sender.richCalls[1].RichMessage)
	}
}

func TestSendRichFallsBackToHTMLChunks(t *testing.T) {
	sender := &fakeSender{richFail: true}
	markup := &telegram.InlineKeyboardMarkup{InlineKeyboard: [][]telegram.InlineKeyboardButton{{{Text: "op", CallbackData: "x"}}}}
	if err := SendRich(sender, 123, sampleBlocks(), "", 77, markup); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(sender.messages) == 0 {
		t.Fatal("expected HTML fallback messages")
	}
	for i, msg := range sender.messages {
		if msg.parseMode != "HTML" || msg.replyTo != 77 {
			t.Errorf("chunk %d: parseMode=%q replyTo=%d", i, msg.parseMode, msg.replyTo)
		}
		last := i == len(sender.messages)-1
		if last && msg.markup != markup {
			t.Errorf("last chunk should carry markup")
		}
		if !last && msg.markup != nil {
			t.Errorf("chunk %d should not carry markup", i)
		}
	}
}

func TestSendRichFallsBackToPlainText(t *testing.T) {
	sender := &fakeSender{richFail: true, msgFail: true}
	if err := SendRich(sender, 123, sampleBlocks(), "", 0, nil); err != nil {
		t.Fatalf("plain fallback should not return error: %v", err)
	}
	if len(sender.messages) < 2 {
		t.Fatalf("expected HTML attempt then plain fallback, got %d messages", len(sender.messages))
	}
	last := sender.messages[len(sender.messages)-1]
	if last.parseMode != "" {
		t.Errorf("plain fallback parseMode=%q want empty", last.parseMode)
	}
	if last.text == "" {
		t.Errorf("plain fallback text empty")
	}
}
