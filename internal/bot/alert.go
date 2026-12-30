package bot

import (
	"log"
	"strconv"

	"github.com/cuteys/ChatGist/internal/alert"
	"github.com/cuteys/ChatGist/internal/format"
	"github.com/cuteys/ChatGist/internal/telegram"
)

type AdminAlertDetails = alert.Details

func (b *Bot) sanitizeSecrets(text string) string {
	return alert.Sanitize(b.cfg, text)
}

// notifySuperAdminsError 将脱敏后的系统异常仅推送到超级管理员的私信窗口
func (b *Bot) notifySuperAdminsError(details AdminAlertDetails) {
	alert.Notify(b.cfg, b.tg, details)
}

// sendRichMessage 实现与原版 Worker 完全一致的四级降级富文本发送
func (b *Bot) sendRichMessage(chatID int64, blocks []format.RichBlock, rawMarkdown string, replyToMessageID int64, markup *telegram.InlineKeyboardMarkup) error {
	chatIDStr := strconv.FormatInt(chatID, 10)

	// 1. 尝试原生 AST blocks 模式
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
	if err := b.tg.SendRichMessageRaw(astReq); err == nil {
		return nil
	}

	// 2. 尝试原生 Markdown 模式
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
		if err := b.tg.SendRichMessageRaw(mdReq); err == nil {
			return nil
		}
	}

	// 3. HTML 降级模式（展开抽屉为 blockquote expandable，对齐表格，安全切片）
	htmlText := format.RichBlocksToHTML(blocks)
	chunks := telegram.SplitMessage(htmlText, 4000)
	htmlOk := true

	for idx, chunk := range chunks {
		var chunkMarkup *telegram.InlineKeyboardMarkup
		if idx == len(chunks)-1 {
			chunkMarkup = markup
		}
		_, err := b.tg.SendMessage(chatID, chunk, "HTML", replyToMessageID, chunkMarkup)
		if err != nil {
			htmlOk = false
			log.Printf("[Bot] HTML sendMessage failed, falling back to plain text: %v", err)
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
		_, _ = b.tg.SendMessage(chatID, chunk, "", replyToMessageID, chunkMarkup)
	}

	return nil
}

// editRichMessage 实现与原版一致的多级降级富文本编辑
func (b *Bot) editRichMessage(chatID int64, messageID int64, blocks []format.RichBlock, markup *telegram.InlineKeyboardMarkup) error {
	chatIDStr := strconv.FormatInt(chatID, 10)

	// 1. 尝试原生 AST blocks 模式
	astReq := telegram.EditRichMessagePayload{
		ChatID:    chatIDStr,
		MessageID: messageID,
		RichMessage: &telegram.RichMessageContent{
			Blocks: blocks,
		},
		ReplyMarkup: markup,
	}
	if err := b.tg.EditRichMessageRaw(astReq); err == nil {
		return nil
	}

	// 2. HTML 降级模式
	htmlText := format.RichBlocksToHTML(blocks)
	if len(htmlText) <= 4000 {
		if _, err := b.tg.EditMessageText(chatID, messageID, htmlText, "HTML", markup); err == nil {
			return nil
		}
	}

	// 3. 纯文本降级模式
	plainText := format.RichBlocksToPlainText(blocks)
	if len(plainText) > 4000 {
		plainText = plainText[:4000]
	}
	_, err := b.tg.EditMessageText(chatID, messageID, plainText, "", markup)
	return err
}
