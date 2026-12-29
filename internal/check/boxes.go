package check

import (
	"bufio"
	"context"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/glamboyosa/teeter/internal/sandbox"
	"github.com/glamboyosa/teeter/internal/suite"
)

// openBoxes makes copies of the project, with everything its tests need.
func (c *checker) openBoxes(work string, included []string, count int) ([]sandbox.Box, error) {
	var boxes []sandbox.Box
	for range count {
		box := sandbox.Box{Dir: filepath.Join(work, fmt.Sprintf("box%d", c.opened))}
		c.opened++
		if err := os.MkdirAll(box.Dir, 0o755); err != nil {
			return nil, err
		}
		if err := c.change.Checkout(box.Dir); err != nil {
			return nil, err
		}
		var err error
		if c.pythons, err = box.LinkDependencies(c.change.Root); err != nil {
			return nil, err
		}
		if err := box.Copy(c.change.Root, included); err != nil {
			return nil, err
		}
		boxes = append(boxes, box)
	}
	return boxes, nil
}

// fewest is the number of pieces below which a trial costs more than it saves.
const fewest = 4

// most is the number of copies that Teeter chooses by itself.
const most = 6

// sideBySide adds copies when that helps. Tests can share a port or a database,
// so the untouched change has to pass in all copies at the same moment first.
// A number that the person chose is not questioned.
func (c *checker) sideBySide(ctx context.Context, boxes []sandbox.Box, open func(int) ([]sandbox.Box, error), deadline time.Time) ([]sandbox.Box, error) {
	count := c.options.Workers
	var alone, worked time.Duration
	var suites []runner
	for _, plan := range c.plans {
		for _, one := range plan.full {
			if !slices.ContainsFunc(suites, func(known runner) bool { return known.Command == one.Command && known.Dir == one.Dir }) {
				suites = append(suites, one)
				alone += one.took
				worked += one.worked
			}
		}
	}
	if count == 0 {
		// A trial that takes a big part of the time would leave less for pulls.
		if c.report.IsAlone || len(c.report.Pieces) < fewest || alone < slow || alone > time.Until(deadline)/8 {
			return boxes, nil
		}
		count = copiesFor(runtime.NumCPU(), worked.Seconds()/alone.Seconds(), freeMemory())
	}
	if count < 2 {
		return boxes, nil
	}
	more, err := open(count - 1)
	if err != nil {
		return nil, err
	}
	all := append(slices.Clone(boxes), more...)
	if c.options.Workers == 0 {
		took, err := c.trial(ctx, all, suites)
		if err != nil {
			return nil, err
		}
		if took == 0 {
			c.update(func() { c.report.IsAlone = true })
			return boxes, c.stillPasses(ctx, boxes[0], suites)
		}
		// Every run is slower in company.
		c.stretch(3*took + grace)
	}
	c.isShared = true
	return all, nil
}

// trial runs every suite in all copies at once. It returns 0 if any fails.
func (c *checker) trial(ctx context.Context, boxes []sandbox.Box, suites []runner) (time.Duration, error) {
	start := time.Now()
	var mu sync.Mutex
	passed := true
	err := c.each(ctx, boxes, len(boxes), func(ctx context.Context, _ sandbox.Box, at int) error {
		for _, one := range suites {
			result, err := c.runOne(ctx, boxes[at], runner{Suite: one.Fresh(), limit: time.Duration(len(boxes)) * one.limit})
			if err != nil {
				return err
			}
			mu.Lock()
			passed = passed && result.Outcome == suite.Passed
			mu.Unlock()
		}
		return nil
	})
	if err != nil || !passed {
		return 0, err
	}
	return time.Since(start), nil
}

// stillPasses runs the suites on the untouched change once more. Tests that got
// in each other's way can leave something behind, such as a row in a database.
// Every pull would then fail, and every piece would look held.
func (c *checker) stillPasses(ctx context.Context, box sandbox.Box, suites []runner) error {
	for _, one := range suites {
		result, err := c.runOne(ctx, box, runner{Suite: one.Fresh(), limit: one.limit})
		if err != nil {
			return err
		}
		if result.Outcome != suite.Passed {
			c.update(func() { c.report.Output = result.Tail })
			return ErrLeftBehind
		}
	}
	return nil
}

func (c *checker) stretch(limit time.Duration) {
	for _, plan := range c.plans {
		for i := range plan.full {
			plan.full[i].limit = max(plan.full[i].limit, limit)
		}
	}
}

// copiesFor fills the cores that one run leaves idle. used is how many it keeps
// busy. free is the memory left in bytes, or 0 when it is not known.
func copiesFor(cores int, used float64, free uint64) int {
	count := min(most, int(math.Round(float64(cores)/max(1, used))))
	// Keep half a gigabyte for everything else, and count one for each more copy.
	const gigabyte = 1 << 30
	if free > 0 {
		count = min(count, 1+int((free-min(free, gigabyte/2))/gigabyte))
	}
	return count
}

// freeMemory reads what Linux could still give to programs.
func freeMemory() uint64 {
	file, err := os.Open("/proc/meminfo")
	if err != nil {
		return 0
	}
	defer file.Close()
	for lines := bufio.NewScanner(file); lines.Scan(); {
		if words := strings.Fields(lines.Text()); len(words) > 1 && words[0] == "MemAvailable:" {
			if kilobytes, err := strconv.ParseUint(words[1], 10, 64); err == nil {
				return kilobytes << 10
			}
		}
	}
	return 0
}

// each shares count jobs between the boxes, and stops at the first error.
func (c *checker) each(ctx context.Context, boxes []sandbox.Box, count int, do func(ctx context.Context, box sandbox.Box, at int) error) error {
	jobs := make(chan int, count)
	for at := range count {
		jobs <- at
	}
	close(jobs)

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	failures := make(chan error, len(boxes))
	var workers sync.WaitGroup
	for _, box := range boxes {
		workers.Add(1)
		go func() {
			defer workers.Done()
			for at := range jobs {
				if err := do(ctx, box, at); err != nil {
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
