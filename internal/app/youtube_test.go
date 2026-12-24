package app

import "testing"

func TestParseYouTubeID(t *testing.T) {
	ok := map[string]string{
		"dQw4w9WgXcQ": "dQw4w9WgXcQ",
		"https://www.youtube.com/watch?v=dQw4w9WgXcQ":  "dQw4w9WgXcQ",
		"https://youtube.com/watch?v=dQw4w9WgXcQ&t=1s": "dQw4w9WgXcQ",
		"https://m.youtube.com/watch?v=dQw4w9WgXcQ":    "dQw4w9WgXcQ",
		"https://youtu.be/dQw4w9WgXcQ":                 "dQw4w9WgXcQ",
		"https://youtu.be/dQw4w9WgXcQ?si=abc":          "dQw4w9WgXcQ",
		"https://www.youtube.com/embed/dQw4w9WgXcQ":    "dQw4w9WgXcQ",
		"https://www.youtube.com/shorts/dQw4w9WgXcQ":   "dQw4w9WgXcQ",
		"  dQw4w9WgXcQ  ":                              "dQw4w9WgXcQ",
	}
	for in, want := range ok {
		if got, valid := ParseYouTubeID(in); !valid || got != want {
			t.Errorf("ParseYouTubeID(%q) = %q, %v; want %q", in, got, valid, want)
		}
	}
	for _, in := range []string{"", "short", "https://vimeo.com/123456789", "https://evil.com/watch?v=dQw4w9WgXcQ", "javascript:alert(1)"} {
		if got, valid := ParseYouTubeID(in); valid {
			t.Errorf("ParseYouTubeID(%q) = %q, want invalid", in, got)
		}
	}
}
