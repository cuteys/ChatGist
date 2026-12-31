package delivery

import (
	"log"
	"strconv"

	"github.com/cuteys/ChatGist/internal/format"
	"github.com/cuteys/ChatGist/internal/telegram"
)

// Sender 收敛降级发送所需的两个 Telegram 接口
type Sender interface {
	SendRichMessageRaw(payload telegram.SendRichMessagePayload) error
	SendMessage(chatID int64, text string, parseMode string, replyToMessageID int64, markup *telegram.InlineKeyboardMarkup) (*telegram.Message, error)
}

// SendRich 按 AST、Markdown、HTML、纯文本四级降级发送富文本消息
func SendRich(tg Sender, chatID int64, blocks []format.RichBlock, rawMarkdown string, replyToMessageID int64, markup *telegram.InlineKeyboardMarkup) error {
	chatIDStr := strconv.FormatInt(chatID, 10)

	sendNative := func(content telegram.RichMessageContent) error {
		req := telegram.SendRichMessagePayload{
			ChatID:      chatIDStr,
			RichMessage: &content,
			ReplyMarkup: markup,
		}
		if replyToMessageID > 0 {
			req.ReplyParameters = &telegram.ReplyParameters{MessageID: replyToMessageID}
		}
		return tg.SendRichMessageRaw(req)
	}
	if err := sendNative(telegram.RichMessageContent{Blocks: blocks}); err == nil {
		return nil
	}
	if rawMarkdown != "" {
		if err := sendNative(telegram.RichMessageContent{Markdown: rawMarkdown}); err == nil {
			return nil
		}
	}

	chunkMarkup := func(index, count int) *telegram.InlineKeyboardMarkup {
		if index == count-1 {
			return markup
		}
		return nil
	}

	// HTML 任一片失败后从头发送纯文本。
	htmlText := format.RichBlocksToHTML(blocks)
	chunks := telegram.SplitMessage(htmlText, 4000)
	htmlOk := true
	for idx, chunk := range chunks {
		if _, err := tg.SendMessage(chatID, chunk, "HTML", replyToMessageID, chunkMarkup(idx, len(chunks))); err != nil {
			htmlOk = false
			detail := "sender error"
			if apiErr, ok := err.(*telegram.RequestError); ok {
				detail = apiErr.Error()
			}
			log.Printf("[Delivery] HTML sendMessage failed, falling back to plain text: %s", detail)
			break
		}
	}
	if htmlOk {
		return nil
	}

	// 纯文本单片失败也继续发送后续片段。
	plainText := format.RichBlocksToPlainText(blocks)
	plainChunks := telegram.SplitMessage(plainText, 4000)
	for idx, chunk := range plainChunks {
		_, _ = tg.SendMessage(chatID, chunk, "", replyToMessageID, chunkMarkup(idx, len(plainChunks)))
	}
	return nil
}
