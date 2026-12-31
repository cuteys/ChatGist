package quota

import (
	"database/sql"
	"strings"
	"time"

	"github.com/cuteys/ChatGist/internal/config"
	"github.com/cuteys/ChatGist/internal/storage"
	"github.com/cuteys/ChatGist/internal/timex"
	"github.com/cuteys/ChatGist/internal/whitelist"
)

type Manager struct {
	cfg       *config.Config
	storage   *storage.Storage
	whitelist *whitelist.Manager
}

type CommandQuota struct {
	Current int `json:"current"`
	Limit   int `json:"limit"`
}

type UserQuotaStatus struct {
	IsPrivileged bool         `json:"isPrivileged"`
	Summary      CommandQuota `json:"summary"`
	Ask          CommandQuota `json:"ask"`
	Query        CommandQuota `json:"query"`
}

func New(cfg *config.Config, store *storage.Storage, wl *whitelist.Manager) *Manager {
	return &Manager{
		cfg:       cfg,
		storage:   store,
		whitelist: wl,
	}
}

func (m *Manager) GetTodayDateString() string {
	return time.Now().In(timex.Location()).Format("2006-01-02")
}

// GetCommandLimit 仅在命令日限额非正时回落到用户日限额，若后者也非正则使用内置默认值。
func (m *Manager) GetCommandLimit(command string) int {
	var configured, fallback int
	switch command {
	case "summary":
		configured, fallback = m.cfg.LimitSummary, 5
	case "ask":
		configured, fallback = m.cfg.LimitAsk, 5
	case "query":
		configured, fallback = m.cfg.LimitQuery, 20
	default:
		return 5
	}
	if configured > 0 {
		return configured
	}
	if m.cfg.UserDailyLimit > 0 {
		return m.cfg.UserDailyLimit
	}
	return fallback
}

func (m *Manager) CheckAndIncrementQuota(userID, command string) (bool, int, int, bool) {
	uid := strings.TrimSpace(userID)
	if m.whitelist.IsAdmin(uid) {
		return true, 0, 999999, true
	}

	limit := m.GetCommandLimit(command)
	today := m.GetTodayDateString()

	count, err := m.storage.IncrementUsage(uid, today, command, limit)
	if err == nil {
		return true, count, limit, false
	}
	if err != sql.ErrNoRows {
		// 数据库异常时降级放行，避免阻断正常使用
		return true, 0, limit, false
	}

	current := limit
	if got, err := m.storage.GetUsageCount(uid, today, command); err == nil {
		current = got
	}
	return false, current, limit, false
}

func (m *Manager) GetUserQuotaStatus(userID string) (*UserQuotaStatus, error) {
	uid := strings.TrimSpace(userID)
	if m.whitelist.IsAdmin(uid) {
		return &UserQuotaStatus{
			IsPrivileged: true,
			Summary:      CommandQuota{Current: 0, Limit: 999999},
			Ask:          CommandQuota{Current: 0, Limit: 999999},
			Query:        CommandQuota{Current: 0, Limit: 999999},
		}, nil
	}

	today := m.GetTodayDateString()
	limits := map[string]int{
		"summary": m.GetCommandLimit("summary"),
		"ask":     m.GetCommandLimit("ask"),
		"query":   m.GetCommandLimit("query"),
	}

	usage, err := m.storage.GetUsageByCommand(uid, today)
	if err != nil {
		return nil, err
	}

	return &UserQuotaStatus{
		IsPrivileged: false,
		Summary:      CommandQuota{Current: usage["summary"], Limit: limits["summary"]},
		Ask:          CommandQuota{Current: usage["ask"], Limit: limits["ask"]},
		Query:        CommandQuota{Current: usage["query"], Limit: limits["query"]},
	}, nil
}

func (m *Manager) CleanOldQuotaRecords() error {
	cutoff := time.Now().In(timex.Location()).AddDate(0, 0, -7).Format("2006-01-02")
	return m.storage.DeleteUsageBefore(cutoff)
}
