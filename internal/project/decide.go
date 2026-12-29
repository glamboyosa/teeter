package project

import (
	"cmp"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/glamboyosa/teeter/internal/check"
	"github.com/glamboyosa/teeter/internal/store"
)

// ErrMoved means the file no longer looks like it did during the check.
var ErrMoved = errors.New("this code changed since the check. Check again first")

var errCannotPutBack = errors.New("the file changed after this piece was taken out, so put it back by hand")

// Decide records a choice about a piece from the latest report. Choosing Out
// edits the file, and leaving Out puts the code back.
func (p *Project) Decide(key string, choice store.Choice, note string) error {
	unlock, err := p.Store.LockDecisions()
	if err != nil {
		return err
	}
	defer unlock()
	report, err := p.Store.Report()
	if err != nil {
		return err
	}
	decisions, err := p.Store.Decisions()
	if err != nil {
		return err
	}
	current := decisions[key]
	if current.Choice == store.Out {
		if choice == store.Out {
			return nil
		}
		if choice == store.Done {
			delete(decisions, key)
			return p.Store.SaveDecisions(decisions)
		}
		if err := p.putBack(current, decisions); err != nil {
			return err
		}
	}
	if choice == "" {
		delete(decisions, key)
		return p.Store.SaveDecisions(decisions)
	}

	decision := store.Decision{Choice: choice, Note: strings.TrimSpace(note), At: time.Now(), Piece: current.Piece}
	if report != nil {
		if i := slices.IndexFunc(report.Pieces, func(piece check.Piece) bool { return piece.Key == key }); i >= 0 {
			decision.Piece, decision.Report = report.Pieces[i], report.ID
		}
	}
	if decision.Piece.File == "" {
		return errors.New("no such piece in the latest check")
	}
	switch choice {
	case store.WantTest, store.Fine:
		decisions[key] = decision
		return p.Store.SaveDecisions(decisions)
	case store.Out:
		return p.takeOut(key, decision, decisions)
	}
	return fmt.Errorf("unknown choice %q", choice)
}

// takeOut saves the decision before it edits the file, because the decision
// can hold the only copy of the code.
func (p *Project) takeOut(key string, decision store.Decision, decisions map[string]store.Decision) error {
	path := p.path(decision)
	raw, err := os.ReadFile(path)
	if err != nil || !utf8.Valid(raw) {
		return ErrMoved
	}
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	text, left := string(raw), ""
	decision.File, decision.Mode = text, info.Mode().Perm()

	if decision.Piece.Whole {
		if strings.TrimSuffix(text, "\n") != strings.Join(decision.Piece.Added, "\n") {
			return ErrMoved
		}
	} else {
		// Line numbers refer to the file as it was checked, so start from there
		// when other pieces of the same check are already out.
		var gone []check.Piece
		for _, other := range decisions {
			if other.Choice != store.Out || other.Report != decision.Report || other.Piece.File != decision.Piece.File {
				continue
			}
			siblings := takenFrom(other, decisions)
			if now, ok := without(other.File, siblings); ok && now == text {
				decision.File, gone = other.File, siblings
				break
			}
		}
		var ok bool
		if left, ok = without(decision.File, append(gone, decision.Piece)); !ok {
			if left, ok = swapAll(text, decision.Piece, true); !ok {
				return ErrMoved
			}
			decision.File = text
		}
	}

	before, hadOne := decisions[key]
	decisions[key] = decision
	if err := p.Store.SaveDecisions(decisions); err != nil {
		return err
	}
	if decision.Piece.Whole {
		err = os.Remove(path)
	} else {
		err = os.WriteFile(path, []byte(left), decision.Mode)
	}
	if err == nil {
		return nil
	}
	if delete(decisions, key); hadOne {
		decisions[key] = before
	}
	return errors.Join(err, p.Store.SaveDecisions(decisions))
}

func (p *Project) putBack(decision store.Decision, decisions map[string]store.Decision) error {
	if p.isBack(decision, decisions) {
		return nil
	}
	path := p.path(decision)
	if decision.Piece.Whole {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return err
		}
		file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, decision.Mode)
		if err != nil {
			return errCannotPutBack
		}
		_, err = file.WriteString(decision.File)
		return errors.Join(err, file.Chmod(decision.Mode), file.Close())
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return errCannotPutBack
	}
	siblings := takenFrom(decision, decisions)
	now, isExact := without(decision.File, siblings)
	text, ok := without(decision.File, except(siblings, decision.Piece.Key))
	if !isExact || !ok || now != string(raw) {
		if text, ok = swapAll(string(raw), decision.Piece, false); !ok {
			return errCannotPutBack
		}
	}
	return os.WriteFile(path, []byte(text), decision.Mode)
}

// isBack reports whether the person already restored the code themselves.
func (p *Project) isBack(decision store.Decision, decisions map[string]store.Decision) bool {
	raw, err := os.ReadFile(p.path(decision))
	if err != nil {
		return false
	}
	if string(raw) == decision.File {
		return true
	}
	if decision.Piece.Whole {
		return false
	}
	restored, ok := without(decision.File, except(takenFrom(decision, decisions), decision.Piece.Key))
	if ok && string(raw) == restored {
		return true
	}
	// The file has other edits too. The code is back if the file holds as many
	// copies of it as the original did.
	for _, part := range decision.Piece.Parts() {
		block := slices.Concat(part.Before, part.Added, part.After)
		if len(part.Added) == 0 || countOf(string(raw), block) < countOf(decision.File, block) {
			return false
		}
	}
	return true
}

func countOf(text string, block []string) int {
	lines, count := strings.Split(text, "\n"), 0
	for i := range lines {
		if i+len(block) <= len(lines) && slices.Equal(lines[i:i+len(block)], block) {
			count++
		}
	}
	return count
}

// retire moves the pieces that are out away from the keys of a new report. The
// same edit can appear again, and it needs its own choice. Undo still works.
func (p *Project) retire() error {
	unlock, err := p.Store.LockDecisions()
	if err != nil {
		return err
	}
	defer unlock()
	decisions, err := p.Store.Decisions()
	if err != nil {
		return err
	}
	kept := map[string]store.Decision{}
	for key, decision := range decisions {
		if decision.Choice == store.Out {
			if p.isBack(decision, decisions) {
				continue
			}
			key = decision.Piece.Key + "@" + decision.Report
		}
		kept[key] = decision
	}
	return p.Store.SaveDecisions(kept)
}

func (p *Project) path(decision store.Decision) string {
	return filepath.Join(p.Root, decision.Piece.File)
}

// takenFrom lists every piece that is out of the same version of a file.
func takenFrom(like store.Decision, decisions map[string]store.Decision) []check.Piece {
	var pieces []check.Piece
	for _, decision := range decisions {
		if decision.Choice == store.Out && decision.Piece.File == like.Piece.File && decision.File == like.File {
			pieces = append(pieces, decision.Piece)
		}
	}
	return pieces
}

func except(pieces []check.Piece, key string) []check.Piece {
	return slices.DeleteFunc(slices.Clone(pieces), func(piece check.Piece) bool { return piece.Key == key })
}

// without takes pieces out of the text their line numbers refer to. It refuses
// when the text does not match them.
func without(text string, pieces []check.Piece) (string, bool) {
	lines := strings.Split(text, "\n")
	var parts []check.Part
	for _, piece := range pieces {
		parts = append(parts, piece.Parts()...)
	}
	// Last edit first, so the lines above each edit are still as they were.
	slices.SortFunc(parts, func(a, b check.Part) int {
		return cmp.Or(cmp.Compare(b.Line, a.Line), cmp.Compare(len(b.Added), len(a.Added)))
	})
	end := len(lines)
	for _, part := range parts {
		from := part.Line - 1 - len(part.Before)
		around := slices.Concat(part.Before, part.Added, part.After)
		if from < 0 || from+len(around) > len(lines) || part.Line-1+len(part.Added) > end {
			return "", false
		}
		if !slices.Equal(lines[from:from+len(around)], around) {
			return "", false
		}
		end = part.Line - 1
	}
	for _, part := range parts {
		start := part.Line - 1
		lines = slices.Concat(lines[:start], part.Removed, lines[start+len(part.Added):])
	}
	return strings.Join(lines, "\n"), true
}

// swapAll finds a piece by the lines around it, for a file that was edited
// since the check. isOut takes the piece out, and otherwise it goes back in.
func swapAll(text string, piece check.Piece, isOut bool) (string, bool) {
	parts := piece.Parts()
	if isOut {
		slices.Reverse(parts)
	}
	for _, part := range parts {
		from, to := part.Removed, part.Added
		if isOut {
			from, to = to, from
		}
		var ok bool
		if text, ok = swap(text, part, from, to); !ok {
			return "", false
		}
	}
	return text, true
}

// swap replaces lines in text, and refuses unless it finds one clear place for
// them. One side of the surrounding lines is enough, because the other side
// may have been taken out too. That side must have been unique in the checked
// file, or it could lead to another block that looks the same.
func swap(text string, around check.Part, from, to []string) (string, bool) {
	lines := strings.Split(text, "\n")
	for i, side := range []struct {
		before, after []string
		isClear       bool
	}{
		{around.Before, around.After, around.BeforeIsUnique || around.AfterIsUnique},
		{around.Before, nil, around.BeforeIsUnique},
		{nil, around.After, around.AfterIsUnique},
	} {
		block := slices.Concat(side.before, from, side.after)
		at := indexOf(lines, block)
		if !side.isClear || at < 0 || indexOf(lines[at+1:], block) >= 0 {
			continue
		}
		if i > 0 && len(to) > 0 && indexOf(lines, slices.Concat(side.before, to, side.after)) >= 0 {
			return "", false // it may be there already, so a person has to look
		}
		start := at + len(side.before)
		return strings.Join(slices.Concat(lines[:start], to, lines[start+len(from):]), "\n"), true
	}
	return "", false
}

// TakenOut counts the pieces that are out of the person's files.
func (p *Project) TakenOut() (int, error) {
	decisions, err := p.Store.Decisions()
	count := 0
	for _, decision := range decisions {
		if decision.Choice == store.Out {
			count++
		}
	}
	return count, err
}
