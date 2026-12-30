package format

import "testing"

func TestDisplayModel(t *testing.T) {
	cases := map[string]string{
		"cirkumstellar/deepseek-v4.1-flash": "deepseek-v4.1-flash",
		"gpt-4o":                            "gpt-4o",
		"":                                  "",
	}
	for in, want := range cases {
		if got := DisplayModel(in); got != want {
			t.Errorf("DisplayModel(%q)=%q want %q", in, got, want)
		}
	}
}
