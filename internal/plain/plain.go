// Package plain shows text from a project the way it really is. Code, file
// names and test output can hold characters that a person cannot see but an
// agent can read, or that make a line look like it came from Teeter.
package plain

import (
	"fmt"
	"strings"
	"unicode"
)

// Text writes hidden characters as visible codes. New lines and tabs stay, and
// Windows line endings become plain ones.
func Text(text string) string {
	text = strings.TrimSuffix(strings.ReplaceAll(text, "\r\n", "\n"), "\r")
	if strings.IndexFunc(text, isHidden) < 0 {
		return text
	}
	var out strings.Builder
	var before rune // the last character, or 0 when it was hidden
	for _, r := range text {
		// Ordinary emoji use one of these after a visible character. A row of
		// them could spell out a message.
		isEmojiPart := (r == '\ufe0f' || r == '\u200d') && before > unicode.MaxASCII && before != '\u200d' && r != before ||
			r == '\ufe0f' && strings.ContainsRune("0123456789#*", before)
		if isHidden(r) && !isEmojiPart {
			fmt.Fprintf(&out, `\u{%x}`, r)
			before = 0
			continue
		}
		out.WriteRune(r)
		before = r
	}
	return out.String()
}

// Line does the same and keeps the text on one line.
func Line(text string) string { return strings.ReplaceAll(Text(text), "\n", `\n`) }

// Quote marks every line as something the project said.
func Quote(text string) string {
	return "| " + strings.ReplaceAll(strings.TrimRight(Text(text), "\n"), "\n", "\n| ")
}

func isHidden(r rune) bool {
	if r == '\n' || r == '\t' {
		return false
	}
	return unicode.In(r, unicode.Other_Default_Ignorable_Code_Point, unicode.Cc, unicode.Cf, unicode.Zl, unicode.Zp, unicode.Variation_Selector)
}
