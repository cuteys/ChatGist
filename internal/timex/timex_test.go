package timex

import (
	"testing"
	"time"
)

func TestLocationIsUTCPlusEight(t *testing.T) {
	loc := Location()
	if loc == nil {
		t.Fatal("Location returned nil")
	}
	_, offset := time.Now().In(loc).Zone()
	if offset != 8*3600 {
		t.Fatalf("offset=%d want %d", offset, 8*3600)
	}
}
