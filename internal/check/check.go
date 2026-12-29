package check

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/glamboyosa/teeter/internal/change"
	"github.com/glamboyosa/teeter/internal/sandbox"
	"github.com/glamboyosa/teeter/internal/suite"
)

// Options controls one check.
type Options struct {
	Dir     string
	Range   string
	Command string        // empty means detect it
	Suite   *suite.Suite  // repeats the command and folder of an earlier check
	Budget  time.Duration // time for pulling pieces, after the first test run
	Workers int
	// Remember looks up and stores earlier pulls of the same code. Optional.
	Remember Memory
	// Changed is called with a copy of the report after every step.
	Changed func(Report)
}

// Memory keeps the results of earlier pulls.
type Memory interface {
	Load(tree string)
	Get(key string) (suite.Result, bool)
	Put(tree, key string, result suite.Result) error
}

// maxDepth stops splitting before pieces become single words of a statement.
const maxDepth = 4

// smallest is the number of added lines below which a piece is left whole.
const smallest = 3

const noTests = "no test command found for it"

// ErrNoneRan means the test command works but there is nothing in it.
var ErrNoneRan = errors.New("the test command ran no tests, so nothing protects this change")

// WhyNoneRan is the reason for a file whose tests are empty.
const WhyNoneRan = "its test command runs no tests"

// WhyFailing starts the reason for a file whose tests fail before any pull.
const WhyFailing = "its tests already fail"

// ErrNoTests means that no part of the change has tests to run.
var ErrNoTests = errors.New("no test command found: pass one, for example  teeter --test \"make test\"")

// ErrTestsFail means the change fails its own tests before anything is pulled.
var ErrTestsFail = errors.New("the tests fail before anything is pulled out")

type checker struct {
	options Options
	change  *change.Change
	files   map[string]change.File
	pythons []string // Python environments in the project
	copied  string   // hash of the ignored files that the tests get

	given    *suite.Suite      // the only suite, when a person named it
	commands map[string]string // the test command found in each folder
	suites   []suite.Suite     // every suite this check runs
	plans    map[string]plan   // for each file with pieces

	mu     sync.Mutex
	report Report
}

// Run checks a change and returns the finished report.
func Run(ctx context.Context, options Options) (Report, error) {
	work, err := os.MkdirTemp("", "teeter-")
	if err != nil {
		return Report{}, err
	}
	defer os.RemoveAll(work)

	diff, err := change.Read(options.Dir, change.Spec{Range: options.Range, IsTest: IsTest}, filepath.Join(work, "objects"))
	if err != nil {
		return Report{}, err
	}
	c := &checker{options: options, change: diff, files: map[string]change.File{}, commands: map[string]string{}, plans: map[string]plan{}}
	switch {
	case options.Command != "":
		c.given = &suite.Suite{Command: options.Command, Dir: diff.Dir}
	case options.Suite != nil:
		c.given = options.Suite
	}
	ignored, err := diff.Ignored(".teeterignore")
	if err != nil {
		return Report{}, err
	}
	c.report = Report{
		ID:        time.Now().UTC().Format("20060102-150405.000"),
		PID:       os.Getpid(),
		Repo:      filepath.Base(diff.Root),
		Root:      diff.Root,
		Label:     diff.Label,
		Range:     options.Range,
		Dir:       options.Dir,
		Tree:      diff.Tree,
		IsGiven:   c.given != nil,
		State:     Running,
		StartedAt: time.Now(),
		Pieces:    []Piece{},
		Skipped:   []Skipped{},
		Tests:     []string{},
		Bare:      []string{},
	}
	for _, file := range diff.Files {
		c.files[file.Path] = file
		pieces, why := piecesOf(file)
		var suites []suite.Suite
		if ignored[file.Path] {
			pieces, why = nil, ""
		}
		if len(pieces) > 0 {
			if suites = c.suitesFor(file.Path); len(suites) == 0 {
				pieces, why = nil, noTests
			}
		}
		for _, tests := range suites {
			if !slices.ContainsFunc(c.suites, func(known suite.Suite) bool { return known.Command == tests.Command && known.Dir == tests.Dir }) {
				c.suites = append(c.suites, tests)
			}
		}
		c.report.Pieces = append(c.report.Pieces, pieces...)
		switch why {
		case "", "not code":
		case "test":
			c.report.Tests = append(c.report.Tests, file.Path)
		default:
			c.report.Skipped = append(c.report.Skipped, Skipped{file.Path, why})
		}
	}
	if len(c.suites) == 0 && slices.ContainsFunc(c.report.Skipped, func(skipped Skipped) bool { return skipped.Why == noTests }) {
		return Report{}, ErrNoTests
	}
	c.report.Command = c.commandFor(c.suites)
	if c.given != nil {
		c.report.TestDir = c.given.Dir
	}
	if options.Remember != nil {
		options.Remember.Load(diff.Tree)
	}
	c.publish()

	err = c.pullAll(ctx, work)
	c.finish(err)
	return settle(c.report), err
}

func (c *checker) pullAll(ctx context.Context, work string) error {
	if len(c.report.Pieces) == 0 {
		return nil
	}
	included, err := c.change.Included(".worktreeinclude")
	if err != nil {
		return err
	}
	if c.copied, err = hashOf(c.change.Root, included); err != nil {
		return err
	}
	boxes := make([]sandbox.Box, max(1, c.options.Workers))
	for i := range boxes {
		boxes[i] = sandbox.Box{Dir: filepath.Join(work, fmt.Sprintf("box%d", i))}
		if err := os.MkdirAll(boxes[i].Dir, 0o755); err != nil {
			return err
		}
		if err := c.change.Checkout(boxes[i].Dir); err != nil {
			return err
		}
		var err error
		if c.pythons, err = boxes[i].LinkDependencies(c.change.Root); err != nil {
			return err
		}
		if err := boxes[i].Copy(c.change.Root, included); err != nil {
			return err
		}
	}
	if err := c.runSuites(ctx, boxes[0]); err != nil {
		return err
	}
	deadline := time.Now().Add(c.options.Budget)
	if err := c.planQuick(ctx, boxes[0], deadline); err != nil {
		return err
	}
	if err := c.pullFiles(ctx, boxes[0], deadline); err != nil {
		return err
	}
	for depth := 0; depth <= maxDepth; depth++ {
		if err := c.pullLevel(ctx, boxes, depth, deadline); err != nil {
			return err
		}
		if depth < maxDepth {
			c.splitLevel(depth)
		}
	}
	return nil
}

// usedPythons picks the environment that belongs to the test folder, because
// two services can have different code under the same package name.
func usedPythons(environments []string, testDir string) []string {
	nearest := ""
	for _, environment := range environments {
		rel, err := filepath.Rel(filepath.Dir(environment), testDir)
		if err == nil && filepath.IsLocal(rel) && len(environment) > len(nearest) {
			nearest = environment
		}
	}
	if nearest == "" {
		nearest = os.Getenv("VIRTUAL_ENV")
	}
	if nearest == "" {
		return environments
	}
	return []string{nearest}
}

// run runs suites in one sandbox until one of them does not pass.
func (c *checker) run(ctx context.Context, box sandbox.Box, tests []runner) (suite.Result, error) {
	var last suite.Result
	var took time.Duration
	for _, one := range tests {
		result, err := c.runOne(ctx, box, one)
		took += result.Took
		last = result
		last.Took = took
		if err != nil || result.Outcome != suite.Passed {
			return last, err
		}
	}
	return last, nil
}

func (c *checker) runOne(ctx context.Context, box sandbox.Box, tests runner) (suite.Result, error) {
	paths, err := box.PythonPath(c.change.Root, usedPythons(c.pythons, filepath.Join(c.change.Root, tests.Dir)))
	if err != nil {
		return suite.Result{}, err
	}
	if len(paths) > 0 {
		if own := os.Getenv("PYTHONPATH"); own != "" {
			paths = append(paths, own)
		}
		tests.Env = append(slices.Clone(tests.Env), "PYTHONPATH="+strings.Join(paths, string(os.PathListSeparator)))
	}
	return tests.Run(ctx, box.Dir, tests.limit)
}

// fullFor returns the suites that could notice any of these files.
func (c *checker) fullFor(files []string) []runner {
	var full []runner
	for _, file := range files {
		for _, tests := range c.plans[file].full {
			if !slices.ContainsFunc(full, func(known runner) bool { return known.Command == tests.Command && known.Dir == tests.Dir }) {
				full = append(full, tests)
			}
		}
	}
	return full
}

// pullTogether takes every piece of the named files out at once.
func (c *checker) pullTogether(ctx context.Context, box sandbox.Box, tests []runner, names []string) (suite.Result, error) {
	for _, name := range names {
		if err := box.Write(name, before(c.files[name]), c.files[name].Mode); err != nil {
			return suite.Result{}, err
		}
	}
	result, err := c.run(ctx, box, tests)
	for _, name := range names {
		text := c.files[name].NewText
		if restoreErr := box.Write(name, &text, c.files[name].Mode); restoreErr != nil {
			return result, restoreErr
		}
	}
	return result, err
}

// pullFiles starts with the whole change, then whole files. A file no test
// notices needs one run instead of one for every piece in it.
func (c *checker) pullFiles(ctx context.Context, box sandbox.Box, deadline time.Time) error {
	pieces := map[string]int{}
	var names []string
	for _, piece := range c.report.Pieces {
		if pieces[piece.File]++; pieces[piece.File] == 1 {
			names = append(names, piece.File)
		}
	}
	if time.Now().After(deadline) {
		return nil
	}
	all, err := c.cached(plan{full: c.fullFor(names)}, c.contents(names), func(tests []runner) (suite.Result, error) {
		return c.pullTogether(ctx, box, tests, names)
	})
	if err != nil {
		return err
	}
	c.update(func() {
		c.report.Pulls++
		c.report.Hollow = all.Outcome == suite.Passed
	})
	for _, name := range names {
		if pieces[name] == 1 {
			continue
		}
		if time.Now().After(deadline) {
			return nil
		}
		result, err := c.cached(c.plans[name], c.contents([]string{name}), func(tests []runner) (suite.Result, error) {
			return c.pullTogether(ctx, box, tests, []string{name})
		})
		if err != nil {
			return err
		}
		c.update(func() {
			c.report.Pulls++
			if result.Outcome != suite.Passed {
				return
			}
			c.report.Bare = append(c.report.Bare, name)
			c.report.Pieces = gather(c.report.Pieces, name)
		})
	}
	return nil
}

// contents names files together with what a pull puts in their place. The same
// code has another answer when it is compared with another commit.
func (c *checker) contents(names []string) string {
	hash := sha256.New()
	for _, name := range names {
		old := "no file"
		if text := before(c.files[name]); text != nil {
			old = "file " + *text
		}
		fmt.Fprintf(hash, "%q %q\n", name, old)
	}
	return fmt.Sprintf("files %x", hash.Sum(nil))
}

// hashOf sums up files by name and content.
func hashOf(root string, names []string) (string, error) {
	if len(names) == 0 {
		return "", nil
	}
	hash := sha256.New()
	for _, name := range names {
		raw, err := os.ReadFile(filepath.Join(root, name))
		if errors.Is(err, fs.ErrNotExist) {
			continue // a link that leads nowhere
		}
		if err != nil {
			return "", err
		}
		fmt.Fprintf(hash, "%q %x\n", name, sha256.Sum256(raw))
	}
	return fmt.Sprintf("%x", hash.Sum(nil)), nil
}

// gather joins every piece of a file into one loose piece.
func gather(pieces []Piece, name string) []Piece {
	var joined []Piece
	at := -1
	for _, piece := range pieces {
		switch {
		case piece.File != name:
			joined = append(joined, piece)
		case at < 0:
			at = len(joined)
			piece.Verdict = Loose
			joined = append(joined, piece)
		default:
			joined[at].More = append(joined[at].More, piece.Part)
			joined[at].Wording = joined[at].Wording && piece.Wording
		}
	}
	joined[at].sign()
	return joined
}

func before(file change.File) *string {
	if file.Status == "added" {
		return nil
	}
	lines := splitLines(file.NewText)
	for i := len(file.Hunks) - 1; i >= 0; i-- {
		hunk := file.Hunks[i]
		start := hunk.NewStart - 1
		if len(hunk.Added) == 0 {
			start++
		}
		lines = replace(lines, start, len(hunk.Added), hunk.Removed)
	}
	text := join(lines)
	return &text
}

func (c *checker) pullLevel(ctx context.Context, boxes []sandbox.Box, depth int, deadline time.Time) error {
	var queue []int
	for i, piece := range c.report.Pieces {
		if piece.depth == depth && piece.Verdict == Waiting {
			queue = append(queue, i)
		}
	}
	// Big pieces first: if time runs out, the most code has been judged.
	sort.SliceStable(queue, func(a, b int) bool {
		return len(c.report.Pieces[queue[a]].Added) > len(c.report.Pieces[queue[b]].Added)
	})

	jobs := make(chan int, len(queue))
	for _, i := range queue {
		jobs <- i
	}
	close(jobs)

	levelCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	failures := make(chan error, len(boxes))
	var workers sync.WaitGroup
	for _, box := range boxes {
		workers.Add(1)
		go func() {
			defer workers.Done()
			for i := range jobs {
				if time.Now().After(deadline) {
					c.update(func() { c.report.Pieces[i].Verdict = Untried })
					continue
				}
				if err := c.pull(levelCtx, box, i); err != nil {
					failures <- err
					cancel()
					return
				}
			}
		}()
	}
	workers.Wait()
	select {
	case err := <-failures:
		return err
	default:
		return nil
	}
}

func (c *checker) pull(ctx context.Context, box sandbox.Box, index int) error {
	c.mu.Lock()
	piece := c.report.Pieces[index]
	c.report.Current = piece.ID
	c.mu.Unlock()
	c.publish()

	name := strings.Join([]string{piece.File, piece.Key, fmt.Sprint(piece.Line)}, "|")
	result, err := c.cached(c.plans[piece.File], name, func(tests []runner) (suite.Result, error) {
		return c.tryTwice(ctx, box, tests, piece)
	})
	if err != nil {
		return err
	}
	c.judge(index, result)
	return nil
}

// keyFor names a result. Everything that can change it is in the key or in the
// tree that results are kept for.
func (c *checker) keyFor(plan plan, name string) string {
	return strings.Join([]string{"3", c.copied, plan.key(), name}, "|")
}

// cached answers from an earlier check of the same code, or pulls. A failure in the quick tests is final. A pass has to be repeated by the full
// tests, for this pull alone: two edits that need each other could pass
// together, although neither can go without the other.
func (c *checker) cached(plan plan, name string, pull func([]runner) (suite.Result, error)) (suite.Result, error) {
	key := c.keyFor(plan, name)
	if c.options.Remember != nil {
		if result, known := c.options.Remember.Get(key); known {
			return result, nil
		}
	}
	if len(plan.quick) > 0 {
		result, err := pull(plan.quick)
		if err != nil {
			return result, err
		}
		if result.Outcome != suite.Passed {
			return result, c.remember(key, result)
		}
	}
	result, err := pull(plan.full)
	if err != nil {
		return result, err
	}
	return result, c.remember(key, result)
}

// remember keeps a result for the next check. A timeout or two different
// answers can come from a busy machine, so the next check tries those again.
func (c *checker) remember(key string, result suite.Result) error {
	if c.options.Remember == nil || result.Outcome == suite.TimedOut || result.Outcome == suite.Unclear {
		return nil
	}
	c.mu.Lock()
	c.report.Learned++
	c.mu.Unlock()
	return c.options.Remember.Put(c.change.Tree, key, result)
}

func (c *checker) judge(index int, result suite.Result) {
	c.update(func() {
		target := &c.report.Pieces[index]
		target.Millis = result.Took.Milliseconds()
		c.report.Pulls++
		switch result.Outcome {
		case suite.Passed:
			target.Verdict = Loose
		case suite.Broken:
			target.Verdict = Stuck
		case suite.Unclear:
			target.Verdict = Unclear
		case suite.TimedOut:
			target.Verdict, target.Note = Held, "the tests hang without it"
		case suite.Failed:
			target.Verdict, target.HeldBy = Held, orEmpty(result.Tests)
			if len(result.Tests) == 0 {
				target.Note = "the test command fails without it"
			}
		}
	})
}

// tryTwice pulls a piece, and pulls it again when one shaky test could be the
// only reason it looks held.
func (c *checker) tryTwice(ctx context.Context, box sandbox.Box, tests []runner, piece Piece) (suite.Result, error) {
	first, err := c.takeOut(ctx, box, tests, piece)
	isShaky := first.Outcome == suite.TimedOut || first.Outcome == suite.Failed && len(first.Tests) < 2
	if err != nil || !isShaky {
		return first, err
	}
	second, err := c.takeOut(ctx, box, tests, piece)
	if err != nil {
		return second, err
	}
	// A crash stops every test and blames whichever was running, so two
	// failures agree even when they name different tests.
	if second.Outcome != first.Outcome {
		first.Outcome, first.Tests = suite.Unclear, nil
		return first, nil
	}
	first.Tests = union(first.Tests, second.Tests)
	return first, nil
}

// takeOut runs tests with one piece gone, and puts it back.
func (c *checker) takeOut(ctx context.Context, box sandbox.Box, tests []runner, piece Piece) (suite.Result, error) {
	file := c.files[piece.File]
	if err := box.Write(piece.File, c.without(piece), file.Mode); err != nil {
		return suite.Result{}, err
	}
	result, err := c.run(ctx, box, tests)
	if restoreErr := box.Write(piece.File, &file.NewText, file.Mode); restoreErr != nil {
		return result, restoreErr
	}
	return result, err
}

// without returns a file's text with a piece out, or nil when that is the
// whole of a new file.
func (c *checker) without(piece Piece) *string {
	if piece.Whole {
		return nil
	}
	lines := replace(splitLines(c.files[piece.File].NewText), piece.Line-1, len(piece.Added), piece.Removed)
	text := join(lines)
	return &text
}

// splitLevel breaks every big piece that is not loose into its statements, so
// that one tested line cannot vouch for forty untested ones.
func (c *checker) splitLevel(depth int) {
	c.update(func() {
		var next []Piece
		for _, piece := range c.report.Pieces {
			next = append(next, piece)
			if piece.depth != depth || piece.split || len(piece.Added) < smallest || (piece.Verdict != Held && piece.Verdict != Stuck) {
				continue
			}
			parts := c.parts(piece)
			if len(parts) == 0 {
				continue
			}
			next[len(next)-1].split = true
			next = append(next, parts...)
		}
		c.report.Pieces = next
	})
}

func (c *checker) parts(piece Piece) []Piece {
	context := splitLines(c.files[piece.File].NewText)
	var parts []Piece
	for _, s := range statements(piece.Added) {
		added := piece.Added[s.start:s.end]
		if isIdle(piece.File, context[:piece.Line+s.start-1], added) || isErased(piece.File, context, piece.Line+s.start, added) {
			continue
		}
		part := newPiece(piece.File, piece.Line+s.start, nil, added, context)
		part.depth = piece.depth + 1
		parts = append(parts, part)
	}
	return parts
}

func (c *checker) finish(err error) {
	c.update(func() {
		now := time.Now()
		c.report.FinishedAt = &now
		c.report.Current = ""
		for i := range c.report.Pieces {
			if c.report.Pieces[i].Verdict == Waiting {
				c.report.Pieces[i].Verdict = Untried
			}
		}
		c.report.State = Done
		if err != nil {
			c.report.State, c.report.Problem = Stopped, err.Error()
			if errors.Is(err, context.Canceled) {
				c.report.Problem = "it did not finish"
			}
		}
	})
}

func (c *checker) update(change func()) {
	c.mu.Lock()
	change()
	c.mu.Unlock()
	c.publish()
}

func (c *checker) publish() {
	if c.options.Changed == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.options.Changed(settle(c.report))
}

func replace(lines []string, start, count int, with []string) []string {
	next := make([]string, 0, len(lines)-count+len(with))
	next = append(next, lines[:start]...)
	next = append(next, with...)
	return append(next, lines[start+count:]...)
}

func join(lines []string) string {
	if len(lines) == 0 {
		return ""
	}
	return strings.Join(lines, "\n") + "\n"
}
