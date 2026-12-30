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

	// 1. 原生 AST blocks 模式
	astReq := telegram.SendRichMessagePayload{
		ChatID: chatIDStr,
		RichMessage: &telegram.RichMessageContent{
			Blocks: blocks,
		},
		ReplyMarkup: markup,
	}
	if replyToMessageID > 0 {
		astReq.ReplyParameters = &telegram.ReplyParameters{MessageID: replyToMessageID}
	}
	if err := tg.SendRichMessageRaw(astReq); err == nil {
		return nil
	}

	// 2. 原生 Markdown 模式
	if rawMarkdown != "" {
		mdReq := telegram.SendRichMessagePayload{
			ChatID: chatIDStr,
			RichMessage: &telegram.RichMessageContent{
				Markdown: rawMarkdown,
			},
			ReplyMarkup: markup,
		}
		if replyToMessageID > 0 {
			mdReq.ReplyParameters = &telegram.ReplyParameters{MessageID: replyToMessageID}
		}
		if err := tg.SendRichMessageRaw(mdReq); err == nil {
			return nil
		}
	}

	// 3. HTML 降级模式，展开抽屉为 blockquote expandable 并按 4000 字节切片
	htmlText := format.RichBlocksToHTML(blocks)
	chunks := telegram.SplitMessage(htmlText, 4000)
	htmlOk := true
	for idx, chunk := range chunks {
		var chunkMarkup *telegram.InlineKeyboardMarkup
		if idx == len(chunks)-1 {
			chunkMarkup = markup
		}
		if _, err := tg.SendMessage(chatID, chunk, "HTML", replyToMessageID, chunkMarkup); err != nil {
			htmlOk = false
			log.Printf("[Delivery] HTML sendMessage failed, falling back to plain text: %v", err)
			break
		}
	}
	if htmlOk {
		return nil
	}

	// 4. 纯文本兜底
	plainText := format.RichBlocksToPlainText(blocks)
	plainChunks := telegram.SplitMessage(plainText, 4000)
	for idx, chunk := range plainChunks {
		var chunkMarkup *telegram.InlineKeyboardMarkup
		if idx == len(plainChunks)-1 {
			chunkMarkup = markup
		}
		_, _ = tg.SendMessage(chatID, chunk, "", replyToMessageID, chunkMarkup)
	}
	return nil
}
