package bot

import (
	"fmt"
	"html"
	"log"
	"strconv"
	"strings"

	"github.com/cuteys/ChatGist/internal/format"
	"github.com/cuteys/ChatGist/internal/telegram"
)

func (b *Bot) handleAdminCommands(msg *telegram.Message, cmd string) {
	userID := ""
	if msg.From != nil {
		userID = strconv.FormatInt(msg.From.ID, 10)
	}

	if !b.whitelist.IsSuperAdmin(userID) {
		return
	}

	parts := strings.Fields(msg.Text)
	targetChatID := msg.Chat.ID

	switch cmd {
	case "addgroup":
		targetGroupID := ""
		groupName := ""
		if len(parts) > 1 {
			targetGroupID = parts[1]
			if len(parts) > 2 {
				groupName = strings.Join(parts[2:], " ")
			}
		} else if isGroupChat(msg.Chat) {
			targetGroupID = strconv.FormatInt(msg.Chat.ID, 10)
			groupName = msg.Chat.Title
		}

		if targetGroupID == "" {
			b.reply(msg, "⚠️ 请指定群组 ID，例如：<code>/addgroup -100123456789 测试群</code>", "HTML")
			return
		}

		err := b.whitelist.AddGroup(targetGroupID, groupName, userID)
		if err != nil {
			b.reply(msg, fmt.Sprintf("❌ 授权失败: %v", err), "")
			return
		}
		b.reply(msg, fmt.Sprintf("✅ 已成功将群组 <code>%s</code> 加入白名单！", html.EscapeString(targetGroupID)), "HTML")

	case "delgroup":
		if len(parts) < 2 {
			b.reply(msg, "⚠️ 请指定要移除的群组 ID，例如：<code>/delgroup -100123456789</code>", "HTML")
			return
		}
		targetGroupID := parts[1]
		err := b.whitelist.RemoveGroup(targetGroupID)
		if err != nil {
			b.reply(msg, fmt.Sprintf("❌ 移除失败: %v", err), "")
			return
		}
		b.reply(msg, fmt.Sprintf("✅ 已成功将群组 <code>%s</code> 移出白名单！", html.EscapeString(targetGroupID)), "HTML")

	case "whitelist", "groups":
		groups, err := b.whitelist.GetWhitelistedGroups()
		if err != nil {
			b.reply(msg, fmt.Sprintf("❌ 查询白名单失败: %v", err), "")
			return
		}
		if len(groups) == 0 {
			b.reply(msg, "📋 当前暂无已授权的白名单群组。", "")
			return
		}
		blocks := format.BuildWhitelistRichBlocks(groups)
		_ = b.sendRichMessage(targetChatID, blocks, "", msg.MessageID, nil)

	case "addadmin":
		if len(parts) < 2 {
			b.reply(msg, "⚠️ 请提供用户 ID，例如：<code>/addadmin 123456789 某用户</code>", "HTML")
			return
		}
		targetUserID := parts[1]
		note := "管理员"
		if len(parts) > 2 {
			note = strings.Join(parts[2:], " ")
		}
		err := b.whitelist.AddAdmin(targetUserID, note, userID)
		if err != nil {
			b.reply(msg, fmt.Sprintf("❌ 添加管理员失败: %v", err), "")
			return
		}
		b.reply(msg, fmt.Sprintf("✅ 已添加数据库管理员 <code>%s</code>（%s）！", targetUserID, html.EscapeString(note)), "HTML")

	case "deladmin":
		if len(parts) < 2 {
			b.reply(msg, "⚠️ 请提供用户 ID，例如：<code>/deladmin 123456789</code>", "HTML")
			return
		}
		targetUserID := parts[1]
		err := b.whitelist.RemoveAdmin(targetUserID)
		if err != nil {
			b.reply(msg, fmt.Sprintf("❌ 移除管理员失败: %v", err), "")
			return
		}
		b.reply(msg, fmt.Sprintf("✅ 已成功移除管理员 <code>%s</code>！", targetUserID), "HTML")

	case "admins":
		superAdmins := b.whitelist.GetSuperAdminIDs()
		dbAdmins, err := b.whitelist.GetAdmins()
		if err != nil {
			b.reply(msg, fmt.Sprintf("❌ 查询管理员列表失败: %v", err), "")
			return
		}
		blocks := format.BuildAdminsRichBlocks(superAdmins, dbAdmins)
		_ = b.sendRichMessage(targetChatID, blocks, "", msg.MessageID, nil)

	case "clearmessages":
		targetGroupID := ""
		if len(parts) > 1 {
			targetGroupID = parts[1]
		} else if isGroupChat(msg.Chat) {
			targetGroupID = strconv.FormatInt(msg.Chat.ID, 10)
		}
		if targetGroupID == "" {
			b.reply(msg, "⚠️ 请指定要清空的群组 ID，例如：<code>/clearmessages -100123456789</code>", "HTML")
			return
		}
		cleaned, err := b.storage.ClearGroupMessages(targetGroupID)
		if err != nil {
			b.reply(msg, fmt.Sprintf("❌ 清理失败: %v", err), "")
			return
		}
		b.reply(msg, fmt.Sprintf("🧹 已成功清空群组 <code>%s</code> 的 %d 条历史消息！", targetGroupID, cleaned), "HTML")

	case "setcommands":
		err := b.RegisterBotCommands()
		if err != nil {
			log.Printf("[Bot] Failed to register bot commands: %v", err)
			b.reply(msg, "❌ 同步指令菜单失败，请稍后重试。", "")
			return
		}
		b.reply(msg, "✅ 已向 Telegram 成功同步分域指令菜单！", "")
	}
}
