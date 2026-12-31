package whitelist

import (
	"log"
	"strings"
	"sync"
	"time"

	"github.com/cuteys/ChatGist/internal/config"
	"github.com/cuteys/ChatGist/internal/storage"
)

type accessStore interface {
	ListWhitelistGroups() ([]*storage.WhitelistGroup, error)
	UpsertWhitelistGroup(string, string, string, int64) error
	DeleteWhitelistGroup(string) error
	ListAdmins() ([]*storage.Admin, error)
	UpsertAdmin(string, string, string, int64) error
	DeleteAdmin(string) error
}

type Manager struct {
	cfg     *config.Config
	storage accessStore
	groups  accessCache
	admins  accessCache
}

type idSet map[string]struct{}

type accessCache struct {
	mu      sync.RWMutex
	ids     idSet
	expires time.Time
	version uint64
}

func (c *accessCache) invalidate() {
	c.mu.Lock()
	c.version++
	c.ids = nil
	c.mu.Unlock()
}

func (c *accessCache) contains(id string, load func() idSet) bool {
	for {
		c.mu.RLock()
		if c.ids != nil && time.Now().Before(c.expires) {
			_, ok := c.ids[id]
			c.mu.RUnlock()
			return ok
		}
		version := c.version
		c.mu.RUnlock()

		ids := load()
		if ids == nil {
			return false
		}

		c.mu.Lock()
		// 读库期间若名单已变更，旧快照不能用于授权或回填。
		if c.version != version {
			c.mu.Unlock()
			continue
		}
		c.ids = ids
		c.expires = time.Now().Add(time.Minute)
		c.mu.Unlock()
		_, ok := ids[id]
		return ok
	}
}

func New(cfg *config.Config, store *storage.Storage) *Manager {
	return &Manager{
		cfg:     cfg,
		storage: store,
	}
}

func (m *Manager) IsSuperAdmin(userID string) bool {
	uid := strings.TrimSpace(userID)
	if uid == "" {
		return false
	}
	for _, admin := range m.cfg.AdminUserIDs {
		if admin == uid {
			return true
		}
	}
	return false
}

func (m *Manager) IsAdmin(userID string) bool {
	uid := strings.TrimSpace(userID)
	if uid == "" {
		return false
	}
	if m.IsSuperAdmin(uid) {
		return true
	}

	return m.admins.contains(uid, func() idSet {
		list, err := m.GetAdmins()
		if err != nil {
			log.Printf("[Whitelist] Failed to load admins: %v", err)
			return nil
		}
		set := make(idSet, len(list))
		for _, a := range list {
			set[a.UserID] = struct{}{}
		}
		return set
	})
}

func (m *Manager) InvalidateCache() {
	m.groups.invalidate()
}

func (m *Manager) InvalidateAdminCache() {
	m.admins.invalidate()
}

func (m *Manager) IsGroupWhitelisted(groupID string) bool {
	gid := strings.TrimSpace(groupID)
	if gid == "" {
		return false
	}

	return m.groups.contains(gid, func() idSet {
		groups, err := m.GetWhitelistedGroups()
		if err != nil {
			return nil
		}
		set := make(idSet, len(groups))
		for _, g := range groups {
			set[g.GroupID] = struct{}{}
		}
		return set
	})
}

func (m *Manager) AddGroup(groupID, groupName, addedBy string) error {
	name := strings.TrimSpace(groupName)
	if name == "" {
		name = "未命名群组"
	}
	err := m.storage.UpsertWhitelistGroup(groupID, name, addedBy, time.Now().UnixMilli())
	if err == nil {
		m.InvalidateCache()
	}
	return err
}

func (m *Manager) RemoveGroup(groupID string) error {
	err := m.storage.DeleteWhitelistGroup(groupID)
	if err == nil {
		m.InvalidateCache()
	}
	return err
}

func (m *Manager) GetWhitelistedGroups() ([]*storage.WhitelistGroup, error) {
	return m.storage.ListWhitelistGroups()
}

func (m *Manager) AddAdmin(userID, userName, addedBy string) error {
	name := strings.TrimSpace(userName)
	if name == "" {
		name = "未命名管理员"
	}
	err := m.storage.UpsertAdmin(userID, name, addedBy, time.Now().UnixMilli())
	if err == nil {
		m.InvalidateAdminCache()
	}
	return err
}

func (m *Manager) RemoveAdmin(userID string) error {
	err := m.storage.DeleteAdmin(userID)
	if err == nil {
		m.InvalidateAdminCache()
	}
	return err
}

func (m *Manager) GetAdmins() ([]*storage.Admin, error) {
	return m.storage.ListAdmins()
}

func (m *Manager) GetSuperAdminIDs() []string {
	return m.cfg.AdminUserIDs
}
