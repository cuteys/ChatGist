package storage

import (
	"fmt"
	"path/filepath"
	"testing"
)

func TestCleanupOldMessagesAndImagesReturnsCountsAndErrors(t *testing.T) {
	store, err := New(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	for i := 1; i <= 3; i++ {
		msg := &Message{
			ID:          fmt.Sprintf("g1_%d", i),
			GroupID:     "g1",
			TimeStamp:   int64(i),
			UserName:    "u",
			Content:     "hello",
			MessageID:   int64(i),
			GroupName:   "测试群",
			MessageTime: "2026-12-30 12:00:00",
		}
		if err := store.SaveMessage(msg); err != nil {
			t.Fatalf("SaveMessage: %v", err)
		}
	}

	textCleaned, imgCleaned, err := store.CleanupOldMessagesAndImages(2, 2)
	if err != nil {
		t.Fatalf("CleanupOldMessagesAndImages: %v", err)
	}
	if textCleaned != 1 || imgCleaned != 0 {
		t.Fatalf("got text=%d img=%d, want 1/0", textCleaned, imgCleaned)
	}

	if err := store.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if _, _, err := store.CleanupOldMessagesAndImages(2, 2); err == nil {
		t.Fatal("expected error after storage closed")
	}
}

func TestGetMessagesAroundReturnsErrorAfterClose(t *testing.T) {
	store, err := New(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if err := store.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if _, err := store.GetMessagesAround("g1", 1, 0, 3, 3); err == nil {
		t.Fatal("expected error after storage closed")
	}
}
