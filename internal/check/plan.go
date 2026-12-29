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
	took   time.Duration
	worked time.Duration
	limit  time.Duration // for one run
}

// plan is how the pieces of one file are judged.
type plan struct {
	// full is every suite that could notice the file, nearest first. A piece is
	// only loose when all of them pass without it.
	full []runner

	// The tests below run first, to save time. A failure in them is final. A
	// pass still needs full. Checks side by side share them, so hold checker.mu.

	last    *runner       // the test file that noticed the piece before this one
	related *runner       // the tests that import the file
	pulled  time.Duration // what the last pass of full took
}

// key names the full tests, so that a remembered result is only used again for
// the same ones.
func (p *plan) key() string {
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
		result, err := c.runOne(ctx, box, runner{Suite: tests.Fresh(), limit: 15 * time.Minute})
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
		passed[key] = runner{Suite: tests, took: result.Took, worked: result.Worked, limit: 3*result.Took + grace}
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
			c.plans[piece.File] = &plan{full: full}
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
var slow = time.Second

// planQuick gives each file the tests that import it as a quicker first run.
func (c *checker) planQuick(box sandbox.Box) {
	for file, plan := range c.plans {
		nearest := plan.full[0]
		if nearest.took < slow {
			continue
		}
		if related, ok := nearest.Related(box.Dir, file); ok {
			plan.related = &runner{Suite: related, limit: nearest.limit}
		}
	}
}

// quick returns the tests to try before the full ones.
func (c *checker) quick(plan *plan) []*runner {
	c.mu.Lock()
	defer c.mu.Unlock()
	var tests []*runner
	for _, one := range []*runner{plan.last, plan.related} {
		if one != nil {
			tests = append(tests, one)
		}
	}
	return tests
}

// missed is called when quick tests did not notice a pull. The last failing test
// file goes at once, and related tests go when they save too little.
func (c *checker) missed(plan *plan, tests *runner, result suite.Result) {
	c.mu.Lock()
	// Later pulls can take far less than the first run, because Go runs only the
	// packages that a pull changes.
	full := plan.pulled
	if full == 0 {
		full = plan.full[0].took
	}
	isUseful := tests == plan.related && !result.IsEmpty && result.Took <= full/2
	c.mu.Unlock()
	if !isUseful {
		c.drop(plan, tests)
	}
}

// drop stops using quick tests that do not help.
func (c *checker) drop(plan *plan, tests *runner) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if plan.last == tests {
		plan.last = nil
	}
	if plan.related == tests {
		plan.related = nil
	}
}

// learn puts the test file that just failed first. Pieces next to each other
// are often held by the same test.
func (c *checker) learn(plan *plan, box sandbox.Box, result suite.Result) {
	if plan.full[0].took < slow {
		return
	}
	if tests := only(box, plan.full, result.Files); tests != nil {
		c.mu.Lock()
		plan.last = tests
		c.mu.Unlock()
	}
}

// only returns a run of the first failing test file, or nil when the suites
// cannot run one file.
func only(box sandbox.Box, tests []runner, files []string) *runner {
	if len(files) == 0 {
		return nil
	}
	for _, one := range tests {
		if narrow, ok := one.Only(box.Dir, files[0]); ok {
			return &runner{Suite: narrow, limit: one.limit}
		}
	}
	return nil
}

// isSound reports whether quick tests pass on the untouched change. If they do
// not, they could blame a piece wrongly.
func (c *checker) isSound(ctx context.Context, box sandbox.Box, tests *runner) (bool, error) {
	key := strings.Join([]string{keyVersion, c.copied, "untouched", tests.Command, tests.Dir}, "|")
	c.mu.Lock()
	sound, known := c.sound[key]
	c.mu.Unlock()
	if known {
		return sound, nil
	}
	var result suite.Result
	if c.options.Remember != nil {
		result, known = c.options.Remember.Get(key)
	}
	if !known {
		var err error
		if result, err = c.runOne(ctx, box, *tests); err != nil {
			return false, err
		}
		if err := c.remember(key, result); err != nil {
			return false, err
		}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.sound[key] = result.Outcome == suite.Passed
	return c.sound[key], nil
}
