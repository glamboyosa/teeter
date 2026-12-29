package check

import (
	"path"
	"regexp"
	"strings"
)

var testPath = regexp.MustCompile(`(?i)(^|/)(tests?|specs?|__tests__|__mocks__|__snapshots__|testdata|fixtures|e2e)/|[._-](test|spec)\.\w+$|(^|/)test_[^/]+\.py$|(^|/)conftest\.py$|_spec\.rb$|_test\.exs$`)

// IsTest recognises a test file by its path.
func IsTest(name string) bool { return testPath.MatchString(name) }

var notCode = map[string]bool{
	".md": true, ".mdx": true, ".txt": true, ".rst": true, ".adoc": true, ".lock": true, ".svg": true, ".snap": true, ".map": true, ".log": true, ".sum": true, ".csv": true,
	// Settings and data. Taking a line out says little about the code.
	".json": true, ".jsonc": true, ".yml": true, ".yaml": true, ".toml": true, ".ini": true,
}

var settings = regexp.MustCompile(`(?i)(^|/)\.github/|(package-lock\.json|pnpm-lock\.yaml|LICENSE|\.\w+ignore|\.gitattributes|\.editorconfig)$`)

// built matches files a tool usually writes. A folder called build can also
// hold real code, so the report names these files.
var built = regexp.MustCompile(`(?i)(^|/)(dist|build|vendor|node_modules)/|(\.min\.(js|css)|\.pb\.go|\.gen\.\w+)$`)

// Dependencies are linked from the real project, so taking a line out of a
// manifest does not uninstall anything and its verdict would mean nothing.
var manifests = map[string]bool{"go.mod": true, "package.json": true, "Cargo.toml": true, "pyproject.toml": true, "requirements.txt": true, "Gemfile": true, "mix.exs": true, "pnpm-workspace.yaml": true}

func isCode(name string) bool {
	return !notCode[strings.ToLower(path.Ext(name))] && !settings.MatchString(name)
}

var hashComments = map[string]bool{".py": true, ".rb": true, ".sh": true, ".yml": true, ".yaml": true, ".toml": true, ".ex": true, ".exs": true}

// isIdle reports lines that cannot change behaviour: blanks and comments. A
// line may belong to a comment that opens above it.
func isIdle(name string, above, lines []string) bool {
	if hashComments[path.Ext(name)] {
		for _, line := range lines {
			line = strings.TrimSpace(line)
			if line != "" && (!strings.HasPrefix(line, "#") || strings.HasPrefix(line, "#!")) {
				return false
			}
		}
		return true
	}
	open := false
	for _, line := range above {
		_, open = isComment(line, open)
	}
	for _, line := range lines {
		var idle bool
		if idle, open = isComment(line, open); !idle {
			return false
		}
	}
	return true
}

// isComment judges one line, and says if a block comment is open after it.
func isComment(line string, open bool) (idle, stillOpen bool) {
	line = strings.TrimSpace(line)
	if !open && !strings.HasPrefix(line, "/*") {
		// A //go: line is a compiler directive.
		return line == "" || strings.HasPrefix(line, "//") && !strings.HasPrefix(line, "//go:"), false
	}
	_, rest, closed := strings.Cut(line, "*/")
	return !closed || strings.TrimSpace(rest) == "", !closed
}

var typed = map[string]bool{".ts": true, ".tsx": true, ".mts": true, ".cts": true}

var typeOnly = regexp.MustCompile(`^(?:export\s+)?(?:declare\s+)?(?:type\s+\w|interface\s+\w|import\s+type\b)`)

// isErased reports TypeScript that only exists for the type checker. It is
// gone when tests run, so no test could ever hold it. text is the whole file
// and line is where lines start in it.
func isErased(name string, text []string, line int, lines []string) bool {
	if !typed[path.Ext(name)] {
		return false
	}
	spans := outermost(lines)
	inType := len(spans) > 0 && isInsideType(text[:min(line-1, len(text))], indentOf(lines[spans[0].start]))
	for _, s := range spans {
		if !inType && !typeOnly.MatchString(strings.TrimSpace(lines[s.start])) && !isIdle(name, text[:min(line-1, len(text))], lines[s.start:s.end]) {
			return false
		}
	}
	return true
}

var cast = regexp.MustCompile(`\s+as\s+(?:const\b|(?:\{[^{}]*\}|[\w.]+(?:<[^<>]*>)?(?:\[\])*)(?:\s*\|\s*(?:\{[^{}]*\}|[\w.]+(?:<[^<>]*>)?(?:\[\])*))*)`)

// sameWithoutTypes reports TypeScript whose casts and comments changed and
// whose running code did not.
func sameWithoutTypes(name string, removed, added []string) bool {
	// In TSX, "Sign in as admin" is text on the page and not a cast.
	if !typed[path.Ext(name)] || path.Ext(name) == ".tsx" {
		return false
	}
	bare := func(lines []string) string {
		var code []string
		for _, line := range lines {
			if isIdle(name, nil, []string{line}) {
				continue
			}
			// A cast follows a value. In "export { a as b }" the word renames.
			if at := strings.Index(line, " as "); at >= 0 && strings.ContainsAny(line[:at], "=(") {
				line = cast.ReplaceAllString(line, "")
			}
			code = append(code, strings.TrimSpace(line))
		}
		return strings.Join(code, "\n")
	}
	// The word "as" inside a string is not a cast.
	text := func(lines []string) string {
		return strings.Join(quoted.FindAllString(strings.Join(lines, "\n"), -1), "\n")
	}
	return bare(removed) == bare(added) && text(removed) == text(added)
}

// isInsideType looks up for the line that opens the block around an edit.
func isInsideType(above []string, indent int) bool {
	for i := len(above) - 1; i >= 0; i-- {
		if strings.TrimSpace(above[i]) == "" || indentOf(above[i]) >= indent {
			continue
		}
		opener := strings.TrimSpace(above[i])
		return typeOnly.MatchString(opener) || (indentOf(above[i]) > 0 && isInsideType(above[:i], indentOf(above[i])))
	}
	return false
}

var quoted = regexp.MustCompile("\"(?:[^\"\\\\]|\\\\.)*\"|'(?:[^'\\\\]|\\\\.)*'|`[^`]*`")

// sameWithoutText reports an edit that only touches text inside quotes.
func sameWithoutText(removed, added []string) bool {
	if len(removed) == 0 || len(added) == 0 {
		return false
	}
	bare := func(lines []string) string { return quoted.ReplaceAllString(strings.Join(lines, "\n"), `""`) }
	return bare(removed) == bare(added)
}

var closer = regexp.MustCompile(`^(?:[)\]}>]|end\b|</|fi\b|done\b|esac\b)`)

// follows are words that continue the statement above them, so that an else
// is never cut away from its if.
var follows = regexp.MustCompile(`^(?:else|elif|elsif|except|finally|catch|rescue|\.|\?|:|&&|\|\||\+ )`)

func indentOf(line string) int {
	width := 0
	for _, char := range line {
		switch char {
		case ' ':
			width++
		case '\t':
			width += 4
		default:
			return width
		}
	}
	return width
}

// span is a range of lines, end not included.
type span struct{ start, end int }

// statements splits lines into the statements at their outermost indentation.
// It reads layout, not grammar, so it works for any formatted language. When
// there is only one statement it looks inside that statement's body.
func statements(lines []string) []span {
	offset := 0
	for {
		spans := outermost(lines)
		if len(spans) != 1 {
			for i := range spans {
				spans[i].start += offset
				spans[i].end += offset
			}
			return spans
		}
		body, start := inside(lines, spans[0])
		if len(body) == 0 || len(body) == len(lines) {
			return nil
		}
		lines, offset = body, offset+start
	}
}

func outermost(lines []string) []span {
	base := -1
	for _, line := range lines {
		if strings.TrimSpace(line) == "" {
			continue
		}
		if width := indentOf(line); base < 0 || width < base {
			base = width
		}
	}
	var spans []span
	open := false
	for i, line := range lines {
		text := strings.TrimSpace(line)
		if text == "" {
			continue
		}
		starts := indentOf(line) == base && !closer.MatchString(text) && !follows.MatchString(text)
		if starts || !open {
			spans = append(spans, span{i, i + 1})
			open = true
			continue
		}
		spans[len(spans)-1].end = i + 1
	}
	return spans
}

// inside returns the lines indented under a statement's first line.
func inside(lines []string, whole span) (body []string, start int) {
	base := indentOf(lines[whole.start])
	first, last := -1, -1
	for i := whole.start + 1; i < whole.end; i++ {
		if strings.TrimSpace(lines[i]) == "" {
			continue
		}
		if indentOf(lines[i]) > base {
			if first < 0 {
				first = i
			}
			last = i
			continue
		}
		if first >= 0 {
			break
		}
	}
	if first < 0 {
		return nil, 0
	}
	return lines[first : last+1], first
}
