package bot

import (
	"math"
	"testing"
)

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
