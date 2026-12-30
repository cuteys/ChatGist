package config

import "testing"

func TestGetEnvIntFallsBackWithDefault(t *testing.T) {
	t.Setenv("TEST_INT", "")
	if got := getEnvInt("TEST_INT", 7); got != 7 {
		t.Fatalf("empty value: got %d want 7", got)
	}
	t.Setenv("TEST_INT", " 42 ")
	if got := getEnvInt("TEST_INT", 7); got != 42 {
		t.Fatalf("valid value: got %d want 42", got)
	}
	t.Setenv("TEST_INT", "abc")
	if got := getEnvInt("TEST_INT", 7); got != 7 {
		t.Fatalf("invalid value: got %d want 7", got)
	}
}

func TestGetEnvBoolParsesAndFallsBack(t *testing.T) {
	cases := []struct {
		val      string
		def      bool
		expected bool
	}{
		{"", false, false},
		{"", true, true},
		{"true", false, true},
		{"YES", false, true},
		{"1", false, true},
		{"false", true, false},
		{"0", true, false},
		{"no", true, false},
		{"maybe", true, true},
		{"maybe", false, false},
	}
	for _, c := range cases {
		t.Setenv("TEST_BOOL", c.val)
		if got := getEnvBool("TEST_BOOL", c.def); got != c.expected {
			t.Errorf("value=%q default=%v: got %v want %v", c.val, c.def, got, c.expected)
		}
	}
}
