package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/glamboyosa/teeter/internal/change"
	"github.com/glamboyosa/teeter/internal/check"
	"github.com/glamboyosa/teeter/internal/mcpserver"
	"github.com/glamboyosa/teeter/internal/plain"
	"github.com/glamboyosa/teeter/internal/project"
	"github.com/glamboyosa/teeter/internal/store"
)

// hookLimit is how long an agent may be kept waiting when it wants to stop.
var hookLimit = 100 * time.Second

// hook answers the Stop hook of Claude Code and Codex, which share a format.
// It sends the agent back to work once for each loose piece it has not heard
// about, and stays quiet about everything else.
func hook(ctx context.Context, in io.Reader, out io.Writer) error {
	var event struct {
		Dir          string `json:"cwd"`
		IsContinuing bool   `json:"stop_hook_active"`
	}
	reply := map[string]string{}
	// Agents read exit code 2 as "keep going", so a problem is a message and
	// never an error.
	if err := json.NewDecoder(in).Decode(&event); err != nil {
		reply["systemMessage"] = "Teeter did not check this change: the agent sent no JSON for its Stop hook"
	} else if !event.IsContinuing {
		ctx, cancel := context.WithTimeout(ctx, hookLimit)
		defer cancel()
		news, err := newlyLoose(ctx, event.Dir)
		switch {
		case err != nil:
			reply["systemMessage"] = "Teeter did not check all of this change: " + err.Error()
		case news != "":
			reply["decision"], reply["reason"] = "block", news
		}
	}
	encoder := json.NewEncoder(out)
	encoder.SetEscapeHTML(false) // the reason is code, and people read it too
	return encoder.Encode(reply)
}

// newlyLoose checks work in progress and describes the loose pieces that the
// agent has not been told about. It returns "" when there is nothing to say.
func newlyLoose(ctx context.Context, dir string) (string, error) {
	found, err := project.Open(dir)
	if err != nil {
		return "", nil // not a git repository
	}
	objects, err := os.MkdirTemp("", "teeter-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(objects)
	current, err := change.Read(dir, change.Spec{IsTest: check.IsTest}, filepath.Join(objects, "objects"))
	if errors.Is(err, change.ErrNoChange) || err == nil && current.IsLastCommit {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	told, err := found.Store.Told()
	if err != nil {
		return "", err
	}
	version := current.Tree + "|" + current.Dir
	if told.Version == version {
		return "", nil
	}
	report, err := found.Check(ctx, project.Settings{Budget: hookLimit / 2, Repeats: true}, nil)
	if errors.Is(err, store.ErrBusy) {
		return "", nil // it gets another turn when the agent stops again
	}
	isSlow := errors.Is(ctx.Err(), context.DeadlineExceeded)
	if errors.Is(err, context.Canceled) && !isSlow {
		return "", nil
	}
	isUnfinished := isSlow || err == nil && report.Count(check.Untried) > 0
	isStuck := isUnfinished && report.Learned == 0
	if !isUnfinished || isStuck {
		// This version is done, or another try would get no further.
		told.Version = version
		if err := found.Store.SaveTold(told); err != nil {
			return "", err
		}
	}
	switch {
	case errors.Is(err, check.ErrNoTests), errors.Is(err, check.ErrNoneRan):
		return "", nil
	case err != nil && !isSlow:
		return "", err
	}
	decisions, err := found.Store.Decisions()
	if err != nil {
		return "", err
	}

	var news []check.Piece
	for _, piece := range report.Pieces {
		_, isDecided := decisions[piece.Key]
		if piece.Verdict == check.Loose && !isDecided && !slices.ContainsFunc(told.Pieces, func(known check.Piece) bool { return project.Covers(known, piece) }) {
			news = append(news, piece)
		}
	}
	if len(news) == 0 && isStuck {
		return "", fmt.Errorf("the tests are too slow to do it in %s. Run teeter yourself", hookLimit)
	}
	if len(news) == 0 {
		return "", nil
	}
	told.Pieces = append(told.Pieces, news...)
	if err := found.Store.SaveTold(told); err != nil {
		return "", err
	}
	var text strings.Builder
	fmt.Fprintf(&text, "Teeter took each piece of your change out and ran %q. Every test still passes without these:\n", plain.Line(report.Command))
	for _, piece := range news {
		fmt.Fprintf(&text, "\n%s\n%s\n", mcpserver.Where(piece), mcpserver.Patch(piece))
	}
	text.WriteString("\nFor each one, add a test that fails without it, or tell the person why it does not need one. Do not delete it to make it disappear: loose means no test noticed, not that the code is unneeded.")
	return text.String(), nil
}
