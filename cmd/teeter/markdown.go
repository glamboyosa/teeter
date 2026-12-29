package main

import (
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"unicode"

	"github.com/glamboyosa/teeter/internal/check"
	"github.com/glamboyosa/teeter/internal/mcpserver"
)

// markFor starts a comment, so that the GitHub Action can find it again. Every
// folder has its own, because one workflow can check several.
func markFor(root, dir string) string {
	folder, err := filepath.Rel(root, dir)
	if err != nil || folder == "." {
		return "<!-- teeter -->"
	}
	return "<!-- teeter " + folder + " -->"
}

var backticks = regexp.MustCompile("`+")

// printMarkdown writes a report for a pull request comment.
func printMarkdown(out io.Writer, mark string, report check.Report) {
	// GitHub refuses a comment of more than 65,536 characters.
	const open, most, longest, widest = 5, 12, 30, 160
	loose := report.Count(check.Loose)
	fmt.Fprintln(out, mark)
	defer listSkipped(out, report)
	switch {
	case len(report.Pieces) == 0 && len(report.Skipped) > 0:
		fmt.Fprintln(out, "**Teeter:** nothing in this change could be checked.")
		return
	case len(report.Pieces) == 0:
		fmt.Fprintln(out, "**Teeter:** this change has no code to check.")
		return
	case loose == 0 && report.Count(check.Untried)+report.Count(check.Unclear) > 0:
		fmt.Fprintf(out, "**Teeter:** nothing loose so far, but not all %d pieces have an answer.\n", len(report.Pieces))
	case loose == 0:
		fmt.Fprintf(out, "**Teeter:** no loose pieces out of %d.\n", len(report.Pieces))
	default:
		fmt.Fprintf(out, "### Teeter: no test protects %d of %d pieces\n\nEach one can be deleted and %s still passes.\n", loose, len(report.Pieces), code(report.Command))
	}

	shown := 0
	for _, piece := range report.Pieces {
		if piece.Verdict != check.Loose {
			continue
		}
		if shown++; shown > most {
			continue
		}
		if shown == open+1 {
			fmt.Fprintf(out, "\n<details><summary>%d more</summary>\n", loose-open)
		}
		where := code(fmt.Sprintf("%s:%d", piece.File, piece.Line))
		if base := os.Getenv("TEETER_LINK_BASE"); base != "" {
			where = fmt.Sprintf("[%s](%s/%s#L%d)", where, base, escapePath(piece.File), piece.Line)
		}
		lines := strings.Split(mcpserver.Patch(piece), "\n")
		if len(lines) > longest {
			lines = append(lines[:longest], fmt.Sprintf("… %d more lines", len(lines)-longest))
		}
		for i, line := range lines {
			if chars := []rune(line); len(chars) > widest {
				lines[i] = string(chars[:widest]) + "…"
			}
		}
		text := strings.Join(lines, "\n")
		fence := fenceFor(text)
		fmt.Fprintf(out, "\n%s\n%sdiff\n%s\n%s\n", where, fence, text, fence)
	}
	if shown > most {
		fmt.Fprintf(out, "\nRun Teeter yourself to see the other %d.\n", shown-most)
	}
	if shown > open {
		fmt.Fprintln(out, "\n</details>")
	}
	for _, group := range []struct {
		verdict check.Verdict
		text    string
	}{
		{check.Untried, "%d pieces were not checked in time."},
		{check.Unclear, "%d pieces are unclear, because a test is unreliable."},
	} {
		if count := report.Count(group.verdict); count > 0 {
			fmt.Fprintf(out, "\n"+group.text+"\n", count)
		}
	}
	if loose > 0 {
		fmt.Fprintln(out, "\nAdd a test that fails without it, or leave it if it does not need one. [What is this?](https://teeter.glamboyosa.xyz)")
	}
}

// fenceFor returns a fence that the code of a pull request cannot close.
func fenceFor(text string) string {
	return strings.Repeat("`", max(3, longestTicks(text)+1))
}

func longestTicks(text string) int {
	longest := 0
	for _, run := range backticks.FindAllString(text, -1) {
		longest = max(longest, len(run))
	}
	return longest
}

// code writes text as code. The spaces keep a backtick at either end apart
// from the marks around it.
func code(text string) string {
	text = strings.Map(func(char rune) rune {
		if unicode.IsControl(char) {
			return ' '
		}
		return char
	}, text)
	if longest := longestTicks(text); longest > 0 {
		mark := strings.Repeat("`", longest+1)
		return mark + " " + text + " " + mark
	}
	return "`" + text + "`"
}

func escapePath(path string) string {
	parts := strings.Split(path, "/")
	for i := range parts {
		parts[i] = url.PathEscape(parts[i])
	}
	return strings.Join(parts, "/")
}

func listSkipped(out io.Writer, report check.Report) {
	const most = 10
	var names []string
	for i, skipped := range report.Skipped {
		if i == most {
			names = append(names, fmt.Sprintf("and %d more", len(report.Skipped)-most))
			break
		}
		names = append(names, code(skipped.File)+" ("+code(skipped.Why)+")")
	}
	if len(names) > 0 {
		fmt.Fprintf(out, "\nNot checked: %s\n", strings.Join(names, ", "))
	}
}
