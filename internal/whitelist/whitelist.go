package whitelist

import (
	"log"
	"strings"
	"sync"
	"time"

	"github.com/cuteys/ChatGist/internal/config"
	"github.com/cuteys/ChatGist/internal/storage"
)

type Manager struct {
	cfg          *config.Config
	storage      *storage.Storage
	cacheMux     sync.RWMutex
	cacheSet     map[string]struct{}
	cacheExpires time.Time
	adminSet     map[string]struct{}
	adminExpires time.Time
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

	m.cacheMux.RLock()
	admins := m.adminSet
	expired := !time.Now().Before(m.adminExpires)
	m.cacheMux.RUnlock()
	if admins == nil || expired {
		list, err := m.GetAdmins()
		if err != nil {
			log.Printf("[Whitelist] Failed to load admins: %v", err)
			return false
		}
		set := make(map[string]struct{}, len(list))
		for _, a := range list {
			set[a.UserID] = struct{}{}
		}
		m.cacheMux.Lock()
		m.adminSet = set
		m.adminExpires = time.Now().Add(60 * time.Second)
		m.cacheMux.Unlock()
		admins = set
	}
	_, ok := admins[uid]
	return ok
}

func (m *Manager) InvalidateCache() {
	m.cacheMux.Lock()
	defer m.cacheMux.Unlock()
	m.cacheSet = nil
}

func (m *Manager) InvalidateAdminCache() {
	m.cacheMux.Lock()
	defer m.cacheMux.Unlock()
	m.adminSet = nil
}

func (m *Manager) IsGroupWhitelisted(groupID string) bool {
	gid := strings.TrimSpace(groupID)
	if gid == "" {
		return false
	}

	m.cacheMux.RLock()
	if m.cacheSet != nil && time.Now().Before(m.cacheExpires) {
		_, ok := m.cacheSet[gid]
		m.cacheMux.RUnlock()
		return ok
	}
	m.cacheMux.RUnlock()

	groups, err := m.GetWhitelistedGroups()
	if err != nil {
		return false
	}

	set := make(map[string]struct{}, len(groups))
	for _, g := range groups {
		set[g.GroupID] = struct{}{}
	}

	m.cacheMux.Lock()
	m.cacheSet = set
	m.cacheExpires = time.Now().Add(60 * time.Second)
	m.cacheMux.Unlock()

	_, ok := set[gid]
	return ok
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
