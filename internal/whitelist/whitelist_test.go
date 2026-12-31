package whitelist

import (
	"path/filepath"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/cuteys/ChatGist/internal/config"
	"github.com/cuteys/ChatGist/internal/storage"
)

func newTestManager(t *testing.T) *Manager {
	t.Helper()
	store, err := storage.New(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("storage.New: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	return New(&config.Config{AdminUserIDs: []string{"10001"}}, store)
}

func TestIsAdminCachesAndInvalidates(t *testing.T) {
	m := newTestManager(t)

	if m.IsAdmin("20002") {
		t.Fatal("user 20002 should not be admin before grant")
	}
	if err := m.AddAdmin("20002", "SubAdmin", "10001"); err != nil {
		t.Fatalf("AddAdmin: %v", err)
	}
	if !m.IsAdmin("20002") {
		t.Fatal("user 20002 should be admin after grant")
	}
	if err := m.RemoveAdmin("20002"); err != nil {
		t.Fatalf("RemoveAdmin: %v", err)
	}
	if m.IsAdmin("20002") {
		t.Fatal("user 20002 should not be admin after revoke")
	}
}

func TestIsAdminHonorsSuperAdminList(t *testing.T) {
	m := newTestManager(t)
	if !m.IsAdmin("10001") {
		t.Fatal("super admin must pass IsAdmin")
	}
	if m.IsAdmin("") {
		t.Fatal("empty user id must not be admin")
	}
}

type pausedStore struct {
	accessStore
	pause func()
}

func (s pausedStore) ListAdmins() ([]*storage.Admin, error) {
	list, err := s.accessStore.ListAdmins()
	if err == nil && len(list) == 1 {
		s.pause()
	}
	return list, err
}

func (s pausedStore) ListWhitelistGroups() ([]*storage.WhitelistGroup, error) {
	list, err := s.accessStore.ListWhitelistGroups()
	if err == nil && len(list) == 1 {
		s.pause()
	}
	return list, err
}

func TestRevokeDuringLoad(t *testing.T) {
	for _, tc := range []struct {
		name, id string
		add      func(*Manager, string, string, string) error
		remove   func(*Manager, string) error
		check    func(*Manager, string) bool
	}{
		{"group", "-10042", (*Manager).AddGroup, (*Manager).RemoveGroup, (*Manager).IsGroupWhitelisted},
		{"admin", "20002", (*Manager).AddAdmin, (*Manager).RemoveAdmin, (*Manager).IsAdmin},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := newTestManager(t)
			if err := tc.add(m, tc.id, "test", "10001"); err != nil {
				t.Fatal(err)
			}
			loaded, resume := make(chan struct{}), make(chan struct{})
			m.storage = pausedStore{m.storage, sync.OnceFunc(func() {
				close(loaded)
				<-resume
			})}
			done := make(chan bool, 1)
			go func() { done <- tc.check(m, tc.id) }()
			select {
			case <-loaded:
			case <-done:
				t.Fatal("lookup skipped the initial load")
			}
			err := tc.remove(m, tc.id)
			close(resume)
			allowed := <-done
			if err != nil {
				t.Fatal(err)
			}
			if allowed {
				t.Error("in-flight lookup allowed revoked ID")
			}
			if tc.check(m, tc.id) {
				t.Error("next lookup used stale cache")
			}
		})
	}
}

func TestAccessCacheTTL(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := newTestManager(t)
		if err := m.AddGroup("-10042", "test", "10001"); err != nil {
			t.Fatal(err)
		}
		if err := m.AddAdmin("20002", "test", "10001"); err != nil {
			t.Fatal(err)
		}
		if !m.IsGroupWhitelisted(" -10042 ") || !m.IsAdmin(" 20002 ") {
			t.Fatal("initial lookup failed")
		}
		// 绕过管理器直接改库，区分缓存命中和到期重读。
		if err := m.storage.DeleteWhitelistGroup("-10042"); err != nil {
			t.Fatal(err)
		}
		if err := m.storage.DeleteAdmin("20002"); err != nil {
			t.Fatal(err)
		}
		time.Sleep(time.Minute - time.Nanosecond)
		if !m.IsGroupWhitelisted("-10042") || !m.IsAdmin("20002") {
			t.Fatal("cache expired early")
		}
		time.Sleep(time.Nanosecond)
		if m.IsGroupWhitelisted("-10042") || m.IsAdmin("20002") {
			t.Fatal("cache still valid at TTL")
		}
	})
}

func TestAccessLoadFailure(t *testing.T) {
	m := newTestManager(t)
	if err := m.AddGroup("-10042", "test", "10001"); err != nil {
		t.Fatal(err)
	}
	if err := m.AddAdmin("20002", "test", "10001"); err != nil {
		t.Fatal(err)
	}
	store := m.storage
	m.storage = newTestManager(t).storage
	if err := m.storage.(*storage.Storage).Close(); err != nil {
		t.Fatal(err)
	}
	if m.IsGroupWhitelisted("-10042") || m.IsAdmin("20002") || !m.IsAdmin("10001") {
		t.Fatal("unexpected access with closed database")
	}
	if m.RemoveGroup("-10042") == nil || m.RemoveAdmin("20002") == nil {
		t.Fatal("lost removal error")
	}
	m.storage = store
	if !m.IsGroupWhitelisted("-10042") || !m.IsAdmin("20002") {
		t.Fatal("failed load cached as an empty list")
	}
}
