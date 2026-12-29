// Package project joins the checker and the store. The CLI, the web app and
// the MCP server all act on a project through it.
package project

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/glamboyosa/teeter/internal/change"
	"github.com/glamboyosa/teeter/internal/check"
	"github.com/glamboyosa/teeter/internal/store"
	"github.com/glamboyosa/teeter/internal/suite"
)

// Project is one repository on this machine.
type Project struct {
	Root  string
	Dir   string // where the user ran Teeter, which decides the scope of a check
	Store *store.Store

	mu     sync.Mutex
	cancel context.CancelFunc // set while this process checks the project
}

// Settings are the parts of a check a person can change.
type Settings struct {
	Dir     string // overrides the project's own Dir
	Range   string
	Command string
	Suite   *suite.Suite // the command and folder of an earlier check
	Repeats bool         // use the command a person gave for this folder
	Budget  time.Duration
	Workers int
}

// Open finds the repository around dir.
func Open(dir string) (*Project, error) {
	dir, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	cmd := change.Git("rev-parse", "--show-toplevel")
	cmd.Dir = dir
	top, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("%s is not inside a git repository", dir)
	}
	root := strings.TrimSpace(string(top))
	saved, err := store.Open(root)
	if err != nil {
		return nil, err
	}
	return &Project{Root: root, Dir: dir, Store: saved}, nil
}

// Check runs a check and saves it as it goes. progress is optional.
func (p *Project) Check(ctx context.Context, settings Settings, progress func(check.Report)) (check.Report, error) {
	unlock, err := p.Store.Lock()
	if err != nil {
		return check.Report{}, err
	}
	defer unlock()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	p.setCancel(cancel)
	defer p.setCancel(nil)

	pulls, err := p.Store.Pulls()
	if err != nil {
		return check.Report{}, err
	}
	// This check replaces the last report, so one that cannot be read is no loss.
	last, err := p.Store.Report()
	isAlone := err == nil && last != nil && last.IsAlone
	dir := settings.Dir
	if dir == "" {
		dir = p.Dir
	}
	if settings.Repeats && settings.Command == "" {
		if settings.Command, err = p.Store.Command(dir); err != nil {
			return check.Report{}, err
		}
	}
	var saveErr error
	isFirst := true
	report, err := check.Run(ctx, check.Options{
		Dir:      dir,
		Range:    settings.Range,
		Command:  settings.Command,
		Suite:    settings.Suite,
		Budget:   settings.Budget,
		Workers:  settings.Workers,
		IsAlone:  isAlone,
		Remember: pulls,
		Changed: func(report check.Report) {
			if err := p.Store.SaveReport(report); err != nil {
				saveErr = err
			}
			if isFirst {
				isFirst = false
				if err := p.retire(); err != nil {
					saveErr = err
				}
			}
			if progress != nil {
				progress(report)
			}
		},
	})
	return report, errors.Join(err, saveErr)
}

func (p *Project) setCancel(cancel context.CancelFunc) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.cancel = cancel
}

// IsChecking reports whether this process is checking the project, so that
// Stop would work.
func (p *Project) IsChecking() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.cancel != nil
}

// Stop ends a check that this process runs.
func (p *Project) Stop() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.cancel != nil {
		p.cancel()
	}
}

// Status is where a request for a test stands. It is measured, never claimed.
type Status string

const (
	Asked   Status = "asked"   // still loose
	Covered Status = "covered" // the latest check found a test that notices
	Changed Status = "changed" // that code is no longer in the change
)

// Request is a test a person asked for.
type Request struct {
	Key    string      `json:"key"`
	Note   string      `json:"note"`
	Status Status      `json:"status"`
	HeldBy []string    `json:"heldBy"`
	Piece  check.Piece `json:"piece"`
}

// Requests lists the tests people asked for and where each one stands.
func Requests(report *check.Report, decisions map[string]store.Decision) []Request {
	requests := []Request{}
	for key, decision := range decisions {
		if decision.Choice != store.WantTest {
			continue
		}
		request := Request{Key: key, Note: decision.Note, Status: Changed, HeldBy: []string{}, Piece: decision.Piece}
		if report != nil {
			request.measure(report.Pieces)
		}
		requests = append(requests, request)
	}
	slices.SortFunc(requests, func(a, b Request) int {
		return strings.Compare(a.Piece.File+a.Key, b.Piece.File+b.Key)
	})
	return requests
}

// measure works out where a request stands. The same lines may by now sit in
// a larger piece, or be split over several smaller ones.
func (r *Request) measure(pieces []check.Piece) {
	held, open := false, false
	for _, piece := range pieces {
		if piece.Key != r.Piece.Key && !overlaps(piece, r.Piece) {
			continue
		}
		if piece.Verdict == check.Held {
			held = true
			r.HeldBy = append(r.HeldBy, piece.HeldBy...)
			continue
		}
		open = open || piece.Verdict != check.Stuck
		if r.Status == Changed {
			r.Status = Asked
		}
	}
	switch {
	case held && !open:
		r.Status = Covered
		slices.Sort(r.HeldBy)
		r.HeldBy = slices.Compact(r.HeldBy)
	case held:
		r.Status, r.HeldBy = Asked, []string{}
	}
}

// overlaps reports whether two pieces from different checks share an edit.
func overlaps(a, b check.Piece) bool {
	if a.File != b.File {
		return false
	}
	for _, one := range a.Parts() {
		for _, two := range b.Parts() {
			if contains(one, two) || contains(two, one) {
				return true
			}
		}
	}
	return false
}

// Covers reports whether every edit of a piece is part of an earlier piece.
func Covers(earlier, piece check.Piece) bool {
	if earlier.File != piece.File {
		return false
	}
	for _, part := range piece.Parts() {
		if !slices.ContainsFunc(earlier.Parts(), func(known check.Part) bool { return contains(known, part) }) {
			return false
		}
	}
	return true
}

// contains compares the lines next to an edit as well, because a short line
// such as "return nil" can appear many times in one file.
func contains(outer, inner check.Part) bool {
	if len(inner.Added) == 0 && !slices.Equal(outer.Removed, inner.Removed) {
		return false
	}
	edge := slices.Concat(inner.Before[max(0, len(inner.Before)-1):], inner.Added, inner.After[:min(1, len(inner.After))])
	return indexOf(slices.Concat(outer.Before, outer.Added, outer.After), edge) >= 0
}

func indexOf(lines, wanted []string) int {
	for i := 0; i+len(wanted) <= len(lines); i++ {
		if slices.Equal(lines[i:i+len(wanted)], wanted) {
			return i
		}
	}
	return -1
}
