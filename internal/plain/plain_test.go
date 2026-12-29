package plain

import "testing"

func TestShowsWhatIsHidden(t *testing.T) {
	for name, c := range map[string]struct{ in, want string }{
		"ordinary code stays":            {"\tif a < b {\n\t\treturn \"é 日本 👩‍💻 ❤️ ❤️‍🔥 1️⃣\"\n", "\tif a < b {\n\t\treturn \"é 日本 👩‍💻 ❤️ ❤️‍🔥 1️⃣\"\n"},
		"tag letters":                    {"a\U000e0072\U000e006e", `a\u{e0072}\u{e006e}`},
		"extra variation selectors":      {"a\U000e0100\ufe01", `a\u{e0100}\u{fe01}`},
		"letters without a shape":        {"a\u3164\u115f\u034f\U000e0080", `a\u{3164}\u{115f}\u{34f}\u{e0080}`},
		"emoji parts in a row":           {"é\ufe0f\u200d\ufe0f\u200d\u200d", "é\ufe0f\u200d" + `\u{fe0f}\u{200d}\u{200d}`},
		"emoji parts after a letter":     {"a\u200d", `a\u{200d}`},
		"text that runs backwards":       {"a\u202eb", `a\u{202e}b`},
		"a return that hides a line":     {"a\rb", `a\u{d}b`},
		"Windows line endings":           {"a\r\nb\r", "a\nb"},
		"terminal colours":               {"\x1b[8ma", `\u{1b}[8ma`},
		"other ways to start a new line": {"a\u2028b\u0085c", `a\u{2028}b\u{85}c`},
	} {
		if got := Text(c.in); got != c.want {
			t.Errorf("%s: got %q, want %q", name, got, c.want)
		}
	}
	if got := Line("a\nb"); got != `a\nb` {
		t.Errorf("Line: %q", got)
	}
	if got := Quote("a\nb\n"); got != "| a\n| b" {
		t.Errorf("Quote: %q", got)
	}
}
