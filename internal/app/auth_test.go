package app

import "testing"

func TestCleanToken(t *testing.T) {
	const tok = "0JtEfSequ0z1hKJbynrVwuAL7L5GnDyNfPpCA_LvkKc"
	for _, in := range []string{
		tok,
		"  " + tok + "  ",
		tok + `\n\nThe`, // скопировано из однострочного лога
		tok + "\n\nThe link",
		tok + ">",
		tok + ".",
	} {
		if got := cleanToken(in); got != tok {
			t.Errorf("cleanToken(%q) = %q", in, got)
		}
	}
	if got := cleanToken(""); got != "" {
		t.Errorf("empty: %q", got)
	}
}
