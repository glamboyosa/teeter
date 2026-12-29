package check

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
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

// ErrTestsFail means the change fails its own tests before anything is pulled.
var ErrTestsFail = errors.New("the tests fail before anything is pulled out")

type checker struct {
	options Options
	change  *change.Change
	suite   suite.Suite
	files   map[string]change.File
	limit   time.Duration
	pythons []string // Python environments the tests may use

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

	diff, err := change.Read(options.Dir, change.Spec{Range: options.Range}, filepath.Join(work, "objects"))
	if err != nil {
		return Report{}, err
	}
	command := options.Command
	testDir := diff.Dir
	if command == "" && options.Suite != nil {
		command, testDir = options.Suite.Command, options.Suite.Dir
	}
	if command == "" {
		if command = suite.Detect(filepath.Join(diff.Root, diff.Dir)); command == "" {
			command, testDir = suite.Detect(diff.Root), ""
		}
		if command == "" {
			return Report{}, errors.New("no test command found: pass one, for example  teeter --test \"make test\"")
		}
	}

	c := &checker{options: options, change: diff, suite: suite.Suite{Command: command, Dir: testDir}, files: map[string]change.File{}}
	c.report = Report{
		ID:        time.Now().UTC().Format("20060102-150405.000"),
		PID:       os.Getpid(),
		Repo:      filepath.Base(diff.Root),
		Root:      diff.Root,
		Label:     diff.Label,
		Range:     options.Range,
		Dir:       options.Dir,
		Tree:      diff.Tree,
		Command:   command,
		TestDir:   testDir,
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
		c.report.Pieces = append(c.report.Pieces, pieces...)
		switch why {
		case "", "not code":
		case "test":
			c.report.Tests = append(c.report.Tests, file.Path)
		default:
			c.report.Skipped = append(c.report.Skipped, Skipped{file.Path, why})
		}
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
	}
	c.pythons = usedPythons(c.pythons, filepath.Join(c.change.Root, c.suite.Dir))

	baseline, err := c.run(ctx, boxes[0], 15*time.Minute)
	if err != nil {
		return err
	}
	c.update(func() {
		c.report.BaseMillis = baseline.Took.Milliseconds()
		if baseline.Outcome != suite.Passed {
			c.report.Output = baseline.Tail
		}
	})
	if baseline.Outcome != suite.Passed {
		return ErrTestsFail
	}
	// A cold first run is slow, so this limit is generous for the warm ones.
	c.limit = 3*baseline.Took + 10*time.Second

	if len(c.report.Pieces) == 0 {
		return nil
	}
	deadline := time.Now().Add(c.options.Budget)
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

// run runs the tests in one sandbox.
func (c *checker) run(ctx context.Context, box sandbox.Box, limit time.Duration) (suite.Result, error) {
	tests := c.suite
	paths, err := box.PythonPath(c.change.Root, c.pythons)
	if err != nil {
		return suite.Result{}, err
	}
	if len(paths) > 0 {
		if own := os.Getenv("PYTHONPATH"); own != "" {
			paths = append(paths, own)
		}
		tests.Env = []string{"PYTHONPATH=" + strings.Join(paths, string(os.PathListSeparator))}
	}
	return tests.Run(ctx, box.Dir, limit)
}

// pullTogether takes every piece of the named files out at once.
func (c *checker) pullTogether(ctx context.Context, box sandbox.Box, names []string) (suite.Result, error) {
	for _, name := range names {
		if err := box.Write(name, before(c.files[name]), c.files[name].Mode); err != nil {
			return suite.Result{}, err
		}
	}
	result, err := c.run(ctx, box, c.limit)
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
	all, err := c.pullTogether(ctx, box, names)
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
		result, err := c.pullTogether(ctx, box, []string{name})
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

	file := c.files[piece.File]
	without := c.without(piece)
	key := strings.Join([]string{c.suite.Command, c.suite.Dir, piece.Key, fmt.Sprint(piece.Line)}, "|")
	result, known := suite.Result{}, false
	if c.options.Remember != nil {
		result, known = c.options.Remember.Get(key)
	}
	if !known {
		if err := box.Write(piece.File, without, file.Mode); err != nil {
			return err
		}
		var err error
		result, err = c.run(ctx, box, c.limit)
		if restoreErr := box.Write(piece.File, &file.NewText, file.Mode); restoreErr != nil {
			return restoreErr
		}
		if err != nil {
			return err
		}
		// A slow machine can cause a timeout, so the next check tries again.
		if c.options.Remember != nil && result.Outcome != suite.TimedOut {
			if err := c.options.Remember.Put(c.change.Tree, key, result); err != nil {
				return err
			}
		}
	}

	c.update(func() {
		target := &c.report.Pieces[index]
		target.Millis = result.Took.Milliseconds()
		c.report.Pulls++
		switch result.Outcome {
		case suite.Passed:
			target.Verdict = Loose
		case suite.Broken:
			target.Verdict = Stuck
		case suite.TimedOut:
			target.Verdict, target.Note = Held, "the tests hang without it"
		case suite.Failed:
			target.Verdict, target.HeldBy = Held, orEmpty(result.Tests)
			if len(result.Tests) == 0 {
				target.Note = "the test command fails without it"
			}
		}
	})
	return nil
}

// without returns the file's text with one piece out, or nil when the piece
// is a whole new file.
func (c *checker) without(piece Piece) *string {
	if piece.Whole {
		return nil
	}
	text := join(replace(splitLines(c.files[piece.File].NewText), piece.Line-1, len(piece.Added), piece.Removed))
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
