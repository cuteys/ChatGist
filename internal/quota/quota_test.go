package quota

import (
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/cuteys/ChatGist/internal/config"
	"github.com/cuteys/ChatGist/internal/storage"
	"github.com/cuteys/ChatGist/internal/whitelist"
)

func newTestManager(t *testing.T, limit int, admins ...string) *Manager {
	t.Helper()
	store, err := storage.New(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("storage.New: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	cfg := &config.Config{LimitAsk: limit, AdminUserIDs: admins}
	return New(cfg, store, whitelist.New(cfg, store))
}

func TestCheckAndIncrementQuotaStopsAtLimit(t *testing.T) {
	m := newTestManager(t, 2)
	for i := 1; i <= 2; i++ {
		allowed, current, limit, _ := m.CheckAndIncrementQuota("40001", "ask")
		if !allowed || current != i || limit != 2 {
			t.Fatalf("attempt %d: allowed=%v current=%d limit=%d", i, allowed, current, limit)
		}
	}
	allowed, current, limit, _ := m.CheckAndIncrementQuota("40001", "ask")
	if allowed || current != 2 || limit != 2 {
		t.Fatalf("limit reached: allowed=%v current=%d limit=%d", allowed, current, limit)
	}
}

func TestCheckAndIncrementQuotaConcurrent(t *testing.T) {
	const limit = 3
	m := newTestManager(t, limit)

	var allowedCount int64
	var wg sync.WaitGroup
	for i := 0; i < 12; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if allowed, _, _, _ := m.CheckAndIncrementQuota("40002", "ask"); allowed {
				atomic.AddInt64(&allowedCount, 1)
			}
		}()
	}
	wg.Wait()

	if allowedCount != limit {
		t.Fatalf("allowed=%d want %d", allowedCount, limit)
	}
}

func TestAdminBypassesQuota(t *testing.T) {
	m := newTestManager(t, 1, "10001")
	allowed, _, _, privileged := m.CheckAndIncrementQuota("10001", "ask")
	if !allowed || !privileged {
		t.Fatalf("admin should bypass quota: allowed=%v privileged=%v", allowed, privileged)
	}
}

func TestGetUserQuotaStatusReturnsErrorWhenQueryFails(t *testing.T) {
	m := newTestManager(t, 5)
	if err := m.storage.Close(); err != nil {
		t.Fatalf("close storage: %v", err)
	}
	status, err := m.GetUserQuotaStatus("40002")
	if err == nil {
		t.Fatalf("expected error after storage closed, got status %+v", status)
	}
}
