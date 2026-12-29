package check

import (
	"context"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/glamboyosa/teeter/internal/sandbox"
	"github.com/glamboyosa/teeter/internal/suite"
)

// runner is a suite that passed on the untouched change.
type runner struct {
	suite.Suite
	took  time.Duration
	limit time.Duration // for one run
}

// plan is how the pieces of one file are judged.
type plan struct {
	// full is every suite that could notice the file, nearest first. A piece is
	// only loose when all of them pass without it.
	full []runner
	// quick is a part of full that runs first, when that saves time. A failure
	// in it is final. A pass still needs the rest of full.
	quick []runner
}

// key names the full tests, so that a remembered result is only used again for
// the same ones.
func (p plan) key() string {
	var names []string
	for _, tests := range p.full {
		names = append(names, tests.Command+"|"+tests.Dir)
	}
	return strings.Join(names, "|")
}

// suitesFor finds the test commands of every folder from a file up to the
// project. In a repository with several projects, the ones above can test a
// file as well, so all of them count.
func (c *checker) suitesFor(file string) []suite.Suite {
	if c.given != nil {
		return []suite.Suite{*c.given}
	}
	var all, inScope []suite.Suite
	for dir := path.Dir(file); ; dir = path.Dir(dir) {
		if dir == "." {
			dir = ""
		}
		command, known := c.commands[dir]
		if !known {
			command = suite.Detect(c.change.Root, dir)
			c.commands[dir] = command
		}
		if command != "" {
			found := suite.Suite{Command: command, Dir: dir}
			all = append(all, found)
			if c.change.Dir == "" || dir == c.change.Dir || strings.HasPrefix(dir, c.change.Dir+"/") {
				inScope = append(inScope, found)
			}
		}
		if dir == "" {
			break
		}
	}
	// Someone who checks one project of several wants that project's tests.
	if len(inScope) > 0 {
		return inScope
	}
	return all
}

// commandFor writes the suites as one command for the folder the check is about.
func (c *checker) commandFor(suites []suite.Suite) string {
	var commands []string
	for _, tests := range suites {
		dir, err := filepath.Rel("/"+c.change.Dir, "/"+tests.Dir)
		if err != nil || dir == "." || c.given != nil {
			commands = append(commands, tests.Command)
			continue
		}
		commands = append(commands, "(cd "+dir+" && "+tests.Command+")")
	}
	return strings.Join(commands, " && ")
}

// runSuites runs every suite once on the untouched change and plans each file.
// The files of a suite that fails cannot be judged. The others still can.
func (c *checker) runSuites(ctx context.Context, box sandbox.Box) error {
	passed := map[string]runner{}
	failed := map[string]bool{}
	empty := map[string]bool{}
	for _, tests := range c.suites {
		result, err := c.runOne(ctx, box, runner{Suite: tests, limit: 15 * time.Minute})
		if err != nil {
			return err
		}
		key := tests.Command + "|" + tests.Dir
		c.update(func() {
			c.report.BaseMillis += result.Took.Milliseconds()
			empty[key] = result.IsEmpty && result.Outcome != suite.Broken
			if result.Outcome != suite.Passed && !empty[key] {
				failed[key] = true
				c.report.Output = result.Tail
			}
		})
		// A cold first run is slow, so this limit is generous for the warm ones.
		passed[key] = runner{Suite: tests, took: result.Took, limit: 3*result.Took + grace}
	}

	blocked := map[string]string{}
	for _, piece := range c.report.Pieces {
		if _, planned := c.plans[piece.File]; planned || blocked[piece.File] != "" {
			continue
		}
		var full []runner
		for _, tests := range c.suitesFor(piece.File) {
			key := tests.Command + "|" + tests.Dir
			if failed[key] {
				blocked[piece.File] = WhyFailing + ": " + c.commandFor([]suite.Suite{tests})
				break
			}
			if !empty[key] {
				full = append(full, passed[key])
			}
		}
		if blocked[piece.File] == "" && len(full) == 0 {
			blocked[piece.File] = WhyNoneRan
		}
		if blocked[piece.File] == "" {
			c.plans[piece.File] = plan{full: full}
		}
	}
	if len(c.plans) == 0 {
		if len(failed) == 0 {
			return ErrNoneRan
		}
		return ErrTestsFail
	}
	c.update(func() {
		c.report.Pieces = slices.DeleteFunc(c.report.Pieces, func(piece Piece) bool { return blocked[piece.File] != "" })
		for file, why := range blocked {
			c.report.Skipped = append(c.report.Skipped, Skipped{file, why})
		}
		slices.SortFunc(c.report.Skipped, func(a, b Skipped) int { return strings.Compare(a.File, b.File) })
	})
	return nil
}

// grace is added to the time a pull may take, for a busy machine.
var grace = 10 * time.Second

// slow is how long the nearest suite takes before running fewer tests pays off.
var slow = 3 * time.Second

// planQuick gives each file a quicker first run: the tests that import it, or
// the nearest suite when there are several.
func (c *checker) planQuick(ctx context.Context, box sandbox.Box, deadline time.Time) error {
	for file, plan := range c.plans {
		nearest := plan.full[0]
		if len(plan.full) > 1 {
			plan.quick = plan.full[:1]
		}
		if nearest.took >= slow && time.Now().Before(deadline) {
			related, ok := nearest.Related(box.Dir, file)
			if ok {
				tests := runner{Suite: related, limit: nearest.limit}
				key := c.keyFor(plan, "untouched "+file)
				var result suite.Result
				known := false
				if c.options.Remember != nil {
					result, known = c.options.Remember.Get(key)
				}
				if !known {
					var err error
					if result, err = c.runOne(ctx, box, tests); err != nil {
						return err
					}
					if err := c.remember(key, result); err != nil {
						return err
					}
				}
				// They must pass on the untouched change, or they could blame a
				// piece wrongly.
				if result.Outcome == suite.Passed && result.Took <= nearest.took/2 {
					plan.quick = []runner{tests}
				}
			}
		}
		c.plans[file] = plan
	}
	return nil
}
