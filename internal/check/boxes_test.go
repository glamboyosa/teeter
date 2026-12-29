package check_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/glamboyosa/teeter/internal/check"
	"github.com/glamboyosa/teeter/internal/testrepo"
)

func TestCopiesFillIdleCores(t *testing.T) {
	const gigabyte = 1 << 30
	for name, c := range map[string]struct {
		cores int
		used  float64
		free  uint64
		want  int
	}{
		"one core":                   {1, 1, 8 * gigabyte, 1},
		"a runner that uses one":     {2, 1.2, 8 * gigabyte, 2},
		"a runner that uses both":    {2, 1.8, 8 * gigabyte, 1},
		"a laptop":                   {10, 3.4, 0, 3},
		"tests that wait for things": {4, 0.1, 0, 4},
		"a big machine":              {64, 1, 0, 6},
		"little memory":              {8, 1, gigabyte, 1},
		"some memory":                {8, 1, 3 * gigabyte, 3},
	} {
		if got := check.CopiesFor(c.cores, c.used, c.free); got != c.want {
			t.Errorf("%s: got %d copies, want %d", name, got, c.want)
		}
	}
}

// oneAtATime makes a project whose tests cannot run twice at the same moment.
// It returns the folders that the tests ran in.
func oneAtATime(t *testing.T, complaint string) (testrepo.Repo, func() []string) {
	door, log := filepath.Join(t.TempDir(), "door"), filepath.Join(t.TempDir(), "log")
	repo := testrepo.New(t, map[string]string{
		"a.sh": "a=1\n\nb=1\n\nc=1\n\nd=1\n\ne=1\n",
		"tests/run.sh": `pwd >> ` + log + `
. ./a.sh
mkdir ` + door + ` || { echo "` + complaint + `"; echo "not ok 1 - serves"; exit 1; }
sleep 0.2
rmdir ` + door + `
[ $a = 2 ] || { echo "not ok 2 - a"; exit 1; }
`})
	repo.Write(map[string]string{"a.sh": "a=2\n\nb=2\n\nc=2\n\nd=2\n\ne=2\n"})
	return repo, func() []string {
		raw, err := os.ReadFile(log)
		if err != nil {
			t.Fatal(err)
		}
		folders := strings.Fields(string(raw))
		slices.Sort(folders)
		return slices.Compact(folders)
	}
}

var onlyAIsHeld = []string{"held a=2", "loose b=2", "loose c=2", "loose d=2", "loose e=2"}

func TestTestsThatCannotShareGetOneCopy(t *testing.T) {
	check.AlwaysUseRelated(t)
	repo, _ := oneAtATime(t, "busy")
	report, err := check.Run(context.Background(), check.Options{Dir: repo.Dir, Command: testCommand, Budget: time.Minute})
	if err != nil || !slices.Equal(verdicts(report), onlyAIsHeld) {
		t.Errorf("got %q, %v, want %q", verdicts(report), err, onlyAIsHeld)
	}
}

func TestAClashIsAskedAgainAlone(t *testing.T) {
	repo, _ := oneAtATime(t, "listen EADDRINUSE: address already in use :::3000")
	report, err := check.Run(context.Background(), check.Options{Dir: repo.Dir, Command: testCommand, Budget: time.Minute, Workers: 2})
	if err != nil || !slices.Equal(verdicts(report), onlyAIsHeld) {
		t.Errorf("got %q, %v, want %q", verdicts(report), err, onlyAIsHeld)
	}
}

func TestTestsThatCanShareGetMoreCopies(t *testing.T) {
	if runtime.NumCPU() < 2 {
		t.Skip("needs two cores")
	}
	check.AlwaysUseRelated(t)
	repo, folders := oneAtATime(t, "busy")
	repo.Write(map[string]string{"tests/run.sh": strings.NewReplacer("mkdir", "true", "rmdir", "true").Replace(repo.Read("tests/run.sh"))})
	report, err := check.Run(context.Background(), check.Options{Dir: repo.Dir, Command: testCommand, Budget: time.Minute})
	if err != nil || !slices.Equal(verdicts(report), onlyAIsHeld) {
		t.Errorf("got %q, %v, want %q", verdicts(report), err, onlyAIsHeld)
	}
	if len(folders()) < 2 {
		t.Errorf("ran only in %q", folders())
	}
}

// Two copies at once leave a row behind, and then the tests fail alone as well.
func TestSaysWhenSharingBrokeTheTests(t *testing.T) {
	if runtime.NumCPU() < 2 {
		t.Skip("needs two cores")
	}
	check.AlwaysUseRelated(t)
	rows, saved := filepath.Join(t.TempDir(), "rows"), memory{}
	repo, _ := oneAtATime(t, "")
	repo.Write(map[string]string{"tests/run.sh": `. ./a.sh
echo row >> ` + rows + `
sleep 0.5
[ "$(wc -l < ` + rows + ` | tr -d ' ')" = 1 ] || { echo "not ok 1 - one row"; exit 1; }
rm ` + rows + `
[ $a = 2 ] || { echo "not ok 2 - a"; exit 1; }
`})
	options := check.Options{Dir: repo.Dir, Command: testCommand, Budget: time.Minute, Remember: saved}
	report, err := check.Run(context.Background(), options)
	if !errors.Is(err, check.ErrLeftBehind) || !report.IsAlone || len(saved) != 0 || report.Count(check.Held) != 0 {
		t.Errorf("got %v, %q, remembered %v", err, verdicts(report), saved)
	}

	if err := os.Remove(rows); err != nil {
		t.Fatal(err)
	}
	options.IsAlone = report.IsAlone
	report, err = check.Run(context.Background(), options)
	if _, statErr := os.Stat(rows); err != nil || statErr == nil || !slices.Contains(verdicts(report), "held a=2") {
		t.Errorf("one copy at a time: got %q, %v", verdicts(report), err)
	}
}
