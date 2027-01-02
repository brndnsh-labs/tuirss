package backend

import "testing"

func TestNormalizeURL(t *testing.T) {
	for in, want := range map[string]string{
		"lwn.net":                 "https://lwn.net",
		" http://x.example/feed ": "http://x.example/feed",
		"https://a.example/?q=1":  "https://a.example/?q=1",
	} {
		if got, err := NormalizeURL(in); err != nil || got != want {
			t.Errorf("NormalizeURL(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, bad := range []string{"", "ftp://x", "https://"} {
		if _, err := NormalizeURL(bad); err == nil {
			t.Errorf("NormalizeURL(%q) should fail", bad)
		}
	}
}
