package bot

import (
	"strconv"
	"strings"

	"github.com/cuteys/ChatGist/internal/telegram"
)

func (b *Bot) handleCallbackQuery(cq *telegram.CallbackQuery) {
	if cq == nil {
		return
	}
	_ = b.tg.AnswerCallbackQuery(cq.ID, "")

	if cq.Data == "" || cq.Data == "noop" || cq.Message == nil {
		return
	}

	if strings.HasPrefix(cq.Data, "qp:") {
		parts := strings.SplitN(cq.Data, ":", 3)
		if len(parts) < 3 {
			return
		}
		page, _ := strconv.Atoi(parts[1])
		keyword := parts[2]

		groupID := strconv.FormatInt(cq.Message.Chat.ID, 10)
		if isGroupChat(cq.Message.Chat) && !b.whitelist.IsGroupWhitelisted(groupID) {
			return
		}

		if page < 1 {
			page = 1
		}
		offset := (page - 1) * queryPageSize

		results, totalCount, err := b.storage.QueryMessages(groupID, keyword, queryPageSize, offset)
		if err != nil || totalCount == 0 {
			return
		}

		blocks, markup := queryView(keyword, totalCount, results, page)
		_ = b.editRichMessage(cq.Message.Chat.ID, cq.Message.MessageID, blocks, markup)
	}
}
