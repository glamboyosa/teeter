// Package check pulls each piece out of a change and records which tests notice.
package check

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/glamboyosa/teeter/internal/change"
)

// Verdict is what happened when a piece was pulled out.
type Verdict string

const (
	Waiting Verdict = "waiting" // not pulled yet
	Held    Verdict = "held"    // a test failed without it
	Loose   Verdict = "loose"   // every test still passed without it
	Stuck   Verdict = "stuck"   // the code does not build without it
	Untried Verdict = "untried" // the time budget ran out first
	Unclear Verdict = "unclear" // the tests gave two different answers without it
)

// Part is one run of changed lines.
type Part struct {
	Line    int      `json:"line"`
	Removed []string `json:"removed"`
	Added   []string `json:"added"`
	Before  []string `json:"before"` // unchanged lines above, for context
	After   []string `json:"after"`
	// Whether Before and After appear only once in the checked file. Other
	// lines cannot show where an edit belongs after the file has changed.
	BeforeIsUnique bool `json:"beforeIsUnique"`
	AfterIsUnique  bool `json:"afterIsUnique"`
}

// Piece is the smallest part of a change that gets its own verdict. Edits to
// one file that no test notices share a piece, because they were pulled
// together and may not build apart.
type Piece struct {
	ID   string `json:"id"`
	Key  string `json:"key"` // the same edit keeps its key between runs
	File string `json:"file"`
	Part
	More    []Part   `json:"more"`
	Whole   bool     `json:"whole"` // the piece is a whole new file
	Verdict Verdict  `json:"verdict"`
	HeldBy  []string `json:"heldBy"`
	Note    string   `json:"note,omitempty"`
	Wording bool     `json:"wording"` // only text inside quotes differs
	Millis  int64    `json:"millis"`

	depth int
	split bool
	// twin tells the same lines with the same surroundings apart. It counts
	// them all, so that when one goes, a choice cannot move to its neighbour.
	twin string
}

// Skipped is a changed file that Teeter cannot judge, and why.
type Skipped struct {
	File string `json:"file"`
	Why  string `json:"why"`
}

// State is how far a run has got.
type State string

const (
	Running State = "running"
	Done    State = "done"
	Stopped State = "stopped"
)

// Report is one check of one change.
type Report struct {
	ID         string     `json:"id"`
	PID        int        `json:"pid"` // process doing the work, to notice when it dies
	Repo       string     `json:"repo"`
	Root       string     `json:"root"`
	Label      string     `json:"label"`
	Range      string     `json:"range"`
	Dir        string     `json:"dir"`
	Tree       string     `json:"tree"`
	Command    string     `json:"command"`
	IsGiven    bool       `json:"isGiven"` // a person named the command
	IsAlone    bool       `json:"isAlone"` // the tests cannot run in two copies at once
	TestDir    string     `json:"testDir"` // folder a given command runs in, from Root
	State      State      `json:"state"`
	Problem    string     `json:"problem,omitempty"`
	Output     string     `json:"output,omitempty"` // test output that explains Problem
	StartedAt  time.Time  `json:"startedAt"`
	FinishedAt *time.Time `json:"finishedAt"`
	BaseMillis int64      `json:"baseMillis"`
	Pulls      int        `json:"pulls"`
	Pieces     []Piece    `json:"pieces"`
	Skipped    []Skipped  `json:"skipped"`
	Tests      []string   `json:"tests"`   // test files that are part of the change
	Hollow     bool       `json:"hollow"`  // tests pass with every piece out at once
	Bare       []string   `json:"bare"`    // files whose whole change no test notices
	Current    string     `json:"current"` // piece being pulled right now
	Learned    int        `json:"-"`       // results that the next check can use
}

// Count returns how many pieces have a verdict.
func (r *Report) Count(verdict Verdict) int {
	count := 0
	for _, piece := range r.Pieces {
		if piece.Verdict == verdict {
			count++
		}
	}
	return count
}

func newPiece(file string, line int, removed, added []string, context []string) Piece {
	from := line - 1
	to := from + len(added)
	piece := Piece{
		File: file,
		Part: Part{
			Line:    line,
			Removed: orEmpty(removed),
			Added:   orEmpty(added),
			Before:  orEmpty(context[max(0, from-3):from]),
			After:   orEmpty(context[min(to, len(context)):min(len(context), to+3)]),
		},
		More:    []Part{},
		Verdict: Waiting,
		HeldBy:  []string{},
		Wording: sameWithoutText(removed, added),
	}
	block := slices.Concat(piece.Before, piece.Added, piece.After)
	piece.BeforeIsUnique = appearsOnce(context, piece.Before)
	piece.AfterIsUnique = appearsOnce(context, piece.After)
	above, twins := 0, 0
	for i := 0; i+len(block) <= len(context); i++ {
		if slices.Equal(context[i:i+len(block)], block) {
			twins++
			if i < from-len(piece.Before) {
				above++
			}
		}
	}
	piece.twin = fmt.Sprintf("%d of %d", above, twins)
	piece.sign()
	return piece
}

func appearsOnce(lines, block []string) bool {
	count := 0
	for i := 0; i+len(block) <= len(lines); i++ {
		if slices.Equal(lines[i:i+len(block)], block) {
			count++
		}
	}
	return count == 1
}

// Parts lists every run of changed lines in the piece.
func (p Piece) Parts() []Part { return append([]Part{p.Part}, p.More...) }

// sign gives the piece its ID and key. The lines around it count too, because
// the same statement can appear twice in one file.
func (p *Piece) sign() {
	parts := []string{p.File, p.twin}
	for _, part := range p.Parts() {
		for _, lines := range [][]string{part.Before, part.Removed, part.Added, part.After} {
			parts = append(parts, strings.Join(lines, "\n"))
		}
	}
	sum := sha256.Sum256([]byte(strings.Join(parts, "\x00")))
	p.ID, p.Key = hex.EncodeToString(sum[:4]), hex.EncodeToString(sum[:12])
}

func orEmpty(lines []string) []string {
	if lines == nil {
		return []string{}
	}
	return lines
}

// piecesOf turns a file's hunks into pieces, and says why when there are none.
func piecesOf(file change.File) (pieces []Piece, why string) {
	switch {
	case file.Skip != "":
		return nil, file.Skip
	case IsTest(file.Path):
		return nil, "test"
	case manifests[path.Base(file.Path)]:
		return nil, "package manifest"
	case built.MatchString(file.Path):
		return nil, "looks generated"
	case !isCode(file.Path):
		return nil, "not code"
	}
	context := splitLines(file.NewText)
	for _, hunk := range file.Hunks {
		line := hunk.NewStart
		if len(hunk.Added) == 0 {
			line++ // git names the line above a pure removal
		}
		above := context[:line-1]
		if isIdle(file.Path, above, hunk.Removed) && isIdle(file.Path, above, hunk.Added) {
			continue
		}
		if slices.Equal(hunk.Removed, hunk.Added) {
			continue // only the newline at the end of the file differs
		}
		if isErased(file.Path, context, line, hunk.Removed) && isErased(file.Path, context, line, hunk.Added) || sameWithoutTypes(file.Path, hunk.Removed, hunk.Added) {
			continue
		}
		pieces = append(pieces, newPiece(file.Path, line, hunk.Removed, hunk.Added, context))
	}
	if file.Status == "added" && len(pieces) == 1 {
		pieces[0].Whole = true
	}
	if len(pieces) == 0 {
		return nil, "not code"
	}
	return pieces, ""
}

func splitLines(text string) []string {
	if text == "" {
		return nil
	}
	return strings.Split(strings.TrimSuffix(text, "\n"), "\n")
}
