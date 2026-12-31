package bot

import (
	"math"
	"testing"

	"github.com/cuteys/ChatGist/internal/telegram"
)

func TestCommandArg(t *testing.T) {
	for _, tc := range []struct{ text, want string }{
		{"", ""},
		{"/ask", ""},
		{"/query   	", ""},
		{"/ask	问题", ""},
		{"/query	甲 乙", "乙"},
		{"/ask   甲  乙	丙　", "甲  乙	丙"},
	} {
		if got := commandArg(tc.text); got != tc.want {
			t.Errorf("commandArg(%q) = %q, want %q", tc.text, got, tc.want)
		}
	}
}

func TestGroupCommandIDs(t *testing.T) {
	var b Bot
	for _, tc := range []struct {
		kind string
		from *telegram.User
		want string
	}{
		{"group", nil, ""},
		{"supergroup", &telegram.User{ID: 42}, "42"},
	} {
		msg := &telegram.Message{Chat: &telegram.Chat{Type: tc.kind, ID: -10042}, From: tc.from}
		group, user, ok := b.groupCommandIDs(msg)
		if !ok || group != "-10042" || user != tc.want {
			t.Errorf("%s: got (%q, %q, %v), want (-10042, %q, true)", tc.kind, group, user, ok, tc.want)
		}
	}
}

func TestParseSummaryArg(t *testing.T) {
	const (
		rangeErr = "⚠️ 请输入有效的时间范围或消息数量，例如：/summary 20 或 /summary 12h"
		zeroErr  = "⚠️ 请输入大于 0 的有效数值。"
	)
	cases := []struct {
		arg      string
		limit    int
		hours    float64
		hasHours bool
		wantErr  string
	}{
		{"", 50, 0, false, ""},
		{"20", 20, 0, false, ""},
		{"12h", 50, 12, true, ""},
		{"2d", 50, 48, true, ""},
		{"30分钟", 50, 0.5, true, ""},
		{"abc", 0, 0, false, rangeErr},
		{"-3", 0, 0, false, rangeErr},
		{"0", 0, 0, false, zeroErr},
	}
	for _, c := range cases {
		limit, hours, hasHours, errText := parseSummaryArg(c.arg)
		if errText != c.wantErr {
			t.Errorf("arg %q: errText=%q want %q", c.arg, errText, c.wantErr)
			continue
		}
		if c.wantErr != "" {
			continue
		}
		if limit != c.limit || hasHours != c.hasHours || math.Abs(hours-c.hours) > 1e-9 {
			t.Errorf("arg %q: got limit=%d hours=%v hasHours=%v, want limit=%d hours=%v hasHours=%v",
				c.arg, limit, hours, hasHours, c.limit, c.hours, c.hasHours)
		}
	}
}
