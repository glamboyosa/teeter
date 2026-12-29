package main

import (
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/glamboyosa/teeter/internal/check"
	"github.com/glamboyosa/teeter/internal/plain"
)

// style colours text on a screen and leaves it plain everywhere else.
type style struct{ on bool }

func newStyle(out io.Writer) style {
	return style{on: isTerminal(out) && os.Getenv("NO_COLOR") == ""}
}

func (s style) paint(code, text string) string {
	if !s.on {
		return text
	}
	return "\x1b[" + code + "m" + text + "\x1b[0m"
}

func (s style) loose(text string) string { return s.paint("38;5;202", text) }
func (s style) bold(text string) string  { return s.paint("1", text) }
func (s style) dim(text string) string   { return s.paint("2", text) }

// screen shows one line of progress that rewrites itself.
type screen struct {
	out  io.Writer
	live bool
	style
}

func newScreen(out io.Writer) *screen {
	return &screen{out: out, live: isTerminal(out), style: newStyle(out)}
}

func (s *screen) progress(report check.Report) {
	if !s.live || report.State != check.Running {
		return
	}
	if report.BaseMillis == 0 {
		s.line("Running your tests once: " + report.Command)
		return
	}
	s.line(s.tower(report) + fmt.Sprintf("  %d loose, %d to go", report.Count(check.Loose), report.Count(check.Waiting)))
}

// tower draws one block for each piece.
func (s *screen) tower(report check.Report) string {
	const widest = 48
	var blocks strings.Builder
	for i, piece := range report.Pieces {
		if i == widest {
			blocks.WriteString(s.dim("…"))
			break
		}
		switch piece.Verdict {
		case check.Loose:
			blocks.WriteString(s.loose("▀"))
		case check.Held:
			blocks.WriteString("█")
		case check.Stuck:
			blocks.WriteString(s.dim("█"))
		default:
			blocks.WriteString(s.dim("·"))
		}
	}
	return blocks.String()
}

func (s *screen) line(text string) { fmt.Fprint(s.out, "\r\x1b[2K"+text) }

func (s *screen) clear() {
	if s.live {
		fmt.Fprint(s.out, "\r\x1b[2K")
	}
}

func printReport(s style, out io.Writer, report check.Report) {
	loose := report.Count(check.Loose)
	if report.ID != "" {
		fmt.Fprintf(out, "%s\n\n", s.dim(plain.Line(report.Label+"  ·  "+report.Command)))
	}

	switch {
	case len(report.Pieces) == 0:
		fmt.Fprintln(out, s.bold("Nothing to pull. This change has no code that Teeter can check."))
		printSkipped(s, out, report)
		return
	case loose == 0 && report.Count(check.Untried) > 0:
		fmt.Fprintln(out, s.bold("Nothing loose so far. Time ran out before every piece was checked."))
	case loose == 0 && report.Count(check.Unclear) > 0:
		fmt.Fprintln(out, s.bold("Nothing loose so far, but some pieces have no clear answer."))
	case loose == 0:
		fmt.Fprintln(out, s.bold("Nothing is loose."))
	default:
		fmt.Fprintf(out, "%s of %d pieces are loose. No test fails without them.\n", s.loose(fmt.Sprint(loose)), len(report.Pieces))
	}
	if report.Hollow {
		fmt.Fprintln(out, s.loose("Your tests still pass with all of these pieces taken out at once."))
	}

	file := ""
	for _, piece := range report.Pieces {
		if piece.Verdict != check.Loose {
			continue
		}
		if piece.File != file {
			file = piece.File
			fmt.Fprintf(out, "\n%s\n", s.bold(plain.Line(file)))
		} else {
			fmt.Fprintln(out)
		}
		printPiece(s, out, piece)
	}

	fmt.Fprintln(out)
	var rest []string
	for _, group := range []struct {
		verdict check.Verdict
		text    string
	}{
		{check.Held, "%d held by a test"},
		{check.Stuck, "%d will not build without them, so tests had no say"},
		{check.Untried, "%d not checked in time, run again to continue"},
		{check.Unclear, "%d unclear, because the tests gave two different answers"},
	} {
		if count := report.Count(group.verdict); count > 0 {
			rest = append(rest, fmt.Sprintf(group.text, count))
		}
	}
	if len(rest) > 0 {
		fmt.Fprintln(out, s.dim(strings.Join(rest, "  ·  ")))
	}
	printSkipped(s, out, report)
	if report.FinishedAt != nil {
		took := report.FinishedAt.Sub(report.StartedAt).Round(time.Second)
		fmt.Fprintln(out, s.dim(fmt.Sprintf("%d pulls in %s", report.Pulls, took)))
	}
	if loose > 0 {
		fmt.Fprintf(out, "\nDecide what to do about them: %s\n", s.bold("teeter open"))
	}
}

func printSkipped(s style, out io.Writer, report check.Report) {
	if len(report.Skipped) == 0 {
		return
	}
	var names []string
	for _, skipped := range report.Skipped {
		names = append(names, plain.Line(skipped.File)+" ("+skipped.Why+")")
	}
	fmt.Fprintln(out, s.dim("Not checked: "+strings.Join(names, ", ")))
}

func printPiece(s style, out io.Writer, piece check.Piece) {
	parts := piece.Parts()
	const most = 3
	for i, part := range parts {
		if i == most && len(parts) > most+1 {
			fmt.Fprintf(out, "    %s\n", s.dim(fmt.Sprintf("… %d more edits in this file", len(parts)-most)))
			return
		}
		printPart(s, out, part)
	}
}

func printPart(s style, out io.Writer, piece check.Part) {
	const most, widest = 6, 100
	fmt.Fprintf(out, "  %s %s\n", s.loose("▀"), s.dim(fmt.Sprintf("line %d", piece.Line)))
	total := len(piece.Added)
	mark, lines := "+", piece.Added
	if total == 0 {
		mark, lines, total = "-", piece.Removed, len(piece.Removed)
	}
	for i, line := range lines {
		if i == most && total > most+1 {
			fmt.Fprintf(out, "    %s\n", s.dim(fmt.Sprintf("… %d more lines", total-most)))
			break
		}
		text := []rune(strings.ReplaceAll(plain.Text(line), "\t", "  "))
		if s.on && len(text) > widest {
			text = append(text[:widest-1], '…')
		}
		fmt.Fprintf(out, "    %s %s\n", s.dim(mark), string(text))
	}
}
