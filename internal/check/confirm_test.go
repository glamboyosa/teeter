package check_test

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/glamboyosa/teeter/internal/check"
	"github.com/glamboyosa/teeter/internal/testrepo"
)

const cart = "total() {\n  echo 12\n}\n\nship() {\n  echo free\n}\n\nend() {\n  echo end\n}\n"

// A test that fails now and then must not make a piece look held.
func TestTwoDifferentAnswersAreUnclear(t *testing.T) {
	state := filepath.Join(t.TempDir(), "failed")
	repo := testrepo.New(t, map[string]string{"cart.sh": cart, "tests/run.sh": testScript})
	repo.Write(map[string]string{
		"cart.sh": strings.Replace(cart, "free", "5", 1),
		// Fails once when shipping is not 5, and never again.
		"tests/run.sh": testScript + `[ "$(ship)" = 5 ] || [ -f ` + state + ` ] || { touch ` + state + `; echo "not ok 2 - ship"; exit 1; }` + "\n",
	})
	// The first look at the whole change would use up the one failure.
	command := "sh tests/run.sh"
	report, err := check.Run(context.Background(), check.Options{Dir: repo.Dir, Command: command, Budget: time.Minute, Changed: func(report check.Report) {
		if report.Pulls == 1 && report.State == check.Running && report.Current == "" {
			os.Remove(state)
		}
	}})
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"unclear echo 5"}; !slices.Equal(verdicts(report), want) {
		t.Errorf("got %q, want %q", verdicts(report), want)
	}
}

// A crash blames whichever test was running at that moment.
func TestTwoFailuresAgreeWhateverTheyBlame(t *testing.T) {
	count := filepath.Join(t.TempDir(), "count")
	repo := testrepo.New(t, map[string]string{"cart.sh": cart, "tests/run.sh": testScript})
	repo.Write(map[string]string{
		"cart.sh":      strings.Replace(cart, "free", "5", 1),
		"tests/run.sh": testScript + `[ "$(ship)" = 5 ] || { echo x >> ` + count + `; echo "not ok 2 - crash $(wc -l < ` + count + ` | tr -d ' ')"; exit 1; }` + "\n",
	})
	report := run(t, repo)
	if want := []string{"held echo 5"}; !slices.Equal(verdicts(report), want) {
		t.Fatalf("got %q, want %q", verdicts(report), want)
	}
	if held := report.Pieces[0].HeldBy; len(held) != 2 {
		t.Errorf("held by %q", held)
	}
}

func TestAChangeWithoutCodeRunsNoTests(t *testing.T) {
	repo := start(t)
	repo.Write(map[string]string{"notes.md": "hello\n", "tests/run.sh": "touch " + filepath.Join(repo.Dir, "ran") + "\n"})
	run(t, repo)
	if _, err := os.Stat(filepath.Join(repo.Dir, "ran")); err == nil {
		t.Error("the tests ran although there was nothing to pull")
	}
}

// jestLike stands in for a project tested with Jest. Every run is written to
// a log, and the related run cannot see one of the two tests.
func jestLike(t *testing.T) (testrepo.Repo, func() []string) {
	log := filepath.Join(t.TempDir(), "log")
	repo := testrepo.New(t, map[string]string{
		".gitignore":   "node_modules\n",
		"package.json": `{"scripts":{"test":"jest"}}`,
		"cart.sh":      cart,
	})
	repo.Write(map[string]string{"node_modules/.bin/jest": `#!/bin/sh
case "$*" in *--findRelatedTests*) kind=related ;; *) kind=full; sleep 0.2 ;; esac
echo $kind >> ` + log + `
. ./cart.sh
[ "$(total 10)" = 13 ] || { echo "not ok 1 - total"; exit 1; }
[ $kind = related ] || [ "$(ship)" = 5 ] || { echo "not ok 2 - ship"; exit 1; }
`})
	if err := os.Chmod(filepath.Join(repo.Dir, "node_modules/.bin/jest"), 0o755); err != nil {
		t.Fatal(err)
	}
	return repo, func() []string {
		raw, err := os.ReadFile(log)
		if err != nil {
			t.Fatal(err)
		}
		return strings.Fields(string(raw))
	}
}

func TestRelatedTestsAreConfirmedByTheFullSuite(t *testing.T) {
	check.AlwaysUseRelated(t)
	repo, runs := jestLike(t)
	repo.Write(map[string]string{"cart.sh": "total() {\n  echo 13\n}\n\nship() {\n  echo 5\n}\n\nend() {\n  echo bye\n}\n"})
	t.Setenv("PATH", filepath.Join(repo.Dir, "node_modules/.bin")+":"+os.Getenv("PATH"))

	report, err := check.Run(context.Background(), check.Options{Dir: repo.Dir, Command: "npm run test", Budget: time.Minute})
	if err != nil {
		t.Fatalf("%v\n%s", err, report.Output)
	}

	// Only the full suite notices that shipping changed.
	if want := []string{"held echo 13", "held echo 5", "loose echo bye"}; !slices.Equal(verdicts(report), want) {
		t.Errorf("got %q, want %q", verdicts(report), want)
	}
	if !slices.Contains(runs(), "related") {
		t.Errorf("runs = %q", runs())
	}
}
