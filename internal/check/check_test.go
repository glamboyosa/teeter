package check_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/glamboyosa/teeter/internal/check"
	"github.com/glamboyosa/teeter/internal/testrepo"
)

// The project under test is a shell script, so a run takes milliseconds.
const (
	testCommand = "sh tests/run.sh"
	testScript  = `. ./cart.sh || { echo SyntaxError; exit 1; }
[ "$(total 10)" = 12 ] || { echo "not ok 1 - total adds tax"; exit 1; }
`
)

func start(t *testing.T) testrepo.Repo {
	return testrepo.New(t, map[string]string{
		"cart.sh":      "total() {\n  echo 12\n}\n\nship() {\n  echo free\n}\n\nend() {\n  echo end\n}\n",
		"tests/run.sh": testScript,
	})
}

func run(t *testing.T, repo testrepo.Repo) check.Report {
	t.Helper()
	report, err := check.Run(context.Background(), check.Options{Dir: repo.Dir, Command: testCommand, Budget: time.Minute, Workers: 2})
	if err != nil {
		t.Fatalf("%v\n%s", err, report.Output)
	}
	return report
}

func verdicts(report check.Report) []string {
	var all []string
	for _, piece := range report.Pieces {
		all = append(all, string(piece.Verdict)+" "+strings.TrimSpace(strings.Join(piece.Added, " ")))
	}
	return all
}

func TestSeparatesHeldFromLoose(t *testing.T) {
	repo := start(t)
	repo.Write(map[string]string{"cart.sh": "total() {\n  echo $(($1 + 2))\n}\n\nship() {\n  echo 5\n}\n\nend() {\n  echo end\n}\n"})
	repo.Write(map[string]string{"tests/run.sh": strings.Replace(testScript, "total 10)\" = 12", "total 20)\" = 22", 1)})

	report := run(t, repo)

	if want := []string{"held echo $(($1 + 2))", "loose echo 5"}; !slices.Equal(verdicts(report), want) {
		t.Fatalf("got %q, want %q", verdicts(report), want)
	}
	if held := report.Pieces[0].HeldBy; !slices.Equal(held, []string{"total adds tax"}) {
		t.Errorf("held by %q", held)
	}
	if report.State != check.Done || report.Hollow || !slices.Equal(report.Tests, []string{"tests/run.sh"}) {
		t.Errorf("state %s, hollow %v, tests %q", report.State, report.Hollow, report.Tests)
	}
}

// One tested line must not vouch for the untested lines next to it.
func TestFindsALooseLineInsideAHeldBlock(t *testing.T) {
	repo := start(t)
	repo.Write(map[string]string{
		"cart.sh":      "total() {\n  base=$1\n  log=yes\n  base=$((base + 2))\n  echo $base\n}\n\nship() {\n  echo free\n}\n\nend() {\n  echo end\n}\n",
		"tests/run.sh": strings.Replace(testScript, "total 10)\" = 12", "total 20)\" = 22", 1),
	})
	report := run(t, repo)
	if !slices.Contains(verdicts(report), "loose log=yes") {
		t.Fatalf("got %q", verdicts(report))
	}
	if report.Count(check.Loose) != 1 {
		t.Errorf("got %q", verdicts(report))
	}
}

// Edits in one file can need each other. If no test notices the file, they are
// one decision, not several that would each break the build.
func TestAFileNoTestNoticesIsOnePiece(t *testing.T) {
	repo := start(t)
	repo.Write(map[string]string{"cart.sh": "total() {\n  echo 12\n}\n\nship() {\n  echo 5\n}\n\nend() {\n  echo bye\n}\n"})
	report := run(t, repo)
	if len(report.Pieces) != 1 || report.Pieces[0].Verdict != check.Loose || len(report.Pieces[0].Parts()) != 2 {
		t.Fatalf("pieces = %+v", report.Pieces)
	}
	if !report.Hollow {
		t.Error("the whole change can go, but the report does not say so")
	}
}

func TestCodeThatWillNotBuildWithoutItIsStuck(t *testing.T) {
	repo := start(t)
	repo.Write(map[string]string{
		"rate.sh":      "rate=2\n",
		"cart.sh":      ". ./rate.sh\ntotal() {\n  echo 12\n}\n\nship() {\n  echo free\n}\n\nend() {\n  echo end\n}\n",
		"tests/run.sh": "[ -f rate.sh ] || { echo 'Cannot find module rate'; exit 1; }\n" + testScript,
	})
	report := run(t, repo)
	if want := []string{"loose . ./rate.sh", "stuck rate=2"}; !slices.Equal(verdicts(report), want) {
		t.Errorf("got %q, want %q", verdicts(report), want)
	}
	if !report.Pieces[1].Whole {
		t.Error("a new file should be marked as whole")
	}
}

func TestStopsWhenTestsAlreadyFail(t *testing.T) {
	repo := start(t)
	repo.Write(map[string]string{"cart.sh": "total() {\n  echo 9\n}\n"})
	report, err := check.Run(context.Background(), check.Options{Dir: repo.Dir, Command: testCommand, Budget: time.Minute})
	if !errors.Is(err, check.ErrTestsFail) || !strings.Contains(report.Output, "total adds tax") {
		t.Errorf("err = %v, output = %q", err, report.Output)
	}
}

func TestSkipsWhatCannotBeJudged(t *testing.T) {
	repo := start(t)
	repo.Write(map[string]string{"README.md": "hi\n", "package.json": "{}\n", "cart.sh": "# a comment\n" + repo.Read("cart.sh")})
	report := run(t, repo)
	if len(report.Pieces) != 0 {
		t.Errorf("pieces = %q", verdicts(report))
	}
	if len(report.Skipped) != 1 || report.Skipped[0].File != "package.json" {
		t.Errorf("skipped = %+v", report.Skipped)
	}
}

func TestRunsOutOfTime(t *testing.T) {
	repo := start(t)
	repo.Write(map[string]string{"cart.sh": "total() {\n  echo $((10 + 2))\n}\n"})
	report, err := check.Run(context.Background(), check.Options{Dir: repo.Dir, Command: testCommand})
	if err != nil {
		t.Fatal(err)
	}
	if report.Count(check.Untried) == 0 || report.Count(check.Waiting) != 0 {
		t.Errorf("got %q", verdicts(report))
	}
}
