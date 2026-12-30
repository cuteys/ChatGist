package bot

import (
	"strconv"

	"github.com/cuteys/ChatGist/internal/alert"
	"github.com/cuteys/ChatGist/internal/delivery"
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

// sendRichMessage 按四级降级发送富文本消息
func (b *Bot) sendRichMessage(chatID int64, blocks []format.RichBlock, rawMarkdown string, replyToMessageID int64, markup *telegram.InlineKeyboardMarkup) error {
	return delivery.SendRich(b.tg, chatID, blocks, rawMarkdown, replyToMessageID, markup)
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
