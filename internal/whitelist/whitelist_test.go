package whitelist

import (
	"path/filepath"
	"testing"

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
