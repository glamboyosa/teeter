package project_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/glamboyosa/teeter/internal/check"
	"github.com/glamboyosa/teeter/internal/project"
	"github.com/glamboyosa/teeter/internal/store"
	"github.com/glamboyosa/teeter/internal/testrepo"
)

const cart = "total() {\n  echo 12\n}\n\nship() {\n  echo free\n}\n\nend() {\n  echo end\n}\n"

func open(t *testing.T) (testrepo.Repo, *project.Project) {
	t.Helper()
	t.Setenv("TEETER_HOME", t.TempDir())
	repo := testrepo.New(t, map[string]string{"cart.sh": cart, "tests/run.sh": "sh -n cart.sh\n"})
	found, err := project.Open(repo.Dir)
	if err != nil {
		t.Fatal(err)
	}
	return repo, found
}

func run(t *testing.T, found *project.Project) check.Report {
	t.Helper()
	report, err := found.Check(context.Background(), project.Settings{Command: "sh tests/run.sh", Budget: time.Minute, Workers: 1}, nil)
	if err != nil {
		t.Fatalf("%v\n%s", err, report.Output)
	}
	return report
}

func requests(t *testing.T, found *project.Project) []project.Request {
	t.Helper()
	report, err := found.Store.Report()
	if err != nil {
		t.Fatal(err)
	}
	decisions, err := found.Store.Decisions()
	if err != nil {
		t.Fatal(err)
	}
	return project.Requests(report, decisions)
}

func TestTakingAPieceOutAndPuttingItBack(t *testing.T) {
	cases := map[string]map[string]string{
		"one line":           {"cart.sh": strings.Replace(cart, "free", "5", 1)},
		"two edits together": {"cart.sh": strings.NewReplacer("free", "5", "echo end", "echo bye").Replace(cart)},
		"an added line":      {"cart.sh": strings.Replace(cart, "ship() {\n", "ship() {\n  weigh=1\n", 1)},
		"a removed line":     {"cart.sh": strings.Replace(cart, "  echo free\n", "  :\n", 1)},
	}
	for name, files := range cases {
		t.Run(name, func(t *testing.T) {
			repo, found := open(t)
			repo.Write(files)
			key := run(t, found).Pieces[0].Key
			if err := found.Decide(key, store.Out, ""); err != nil {
				t.Fatal(err)
			}
			if got := repo.Read("cart.sh"); got != cart {
				t.Errorf("after taking it out:\n%s", got)
			}
			if err := found.Decide(key, "", ""); err != nil {
				t.Fatal(err)
			}
			if got := repo.Read("cart.sh"); got != files["cart.sh"] {
				t.Errorf("after undo:\n%s", got)
			}
		})
	}
}

// A new file is deleted, because an empty one would not build in most languages.
func TestTakingOutANewFile(t *testing.T) {
	repo, found := open(t)
	const text = "gift=1\nwrap=2" // no newline at the end
	repo.Write(map[string]string{"gift.sh": text})
	key := run(t, found).Pieces[0].Key
	if err := found.Decide(key, store.Out, ""); err != nil {
		t.Fatal(err)
	}
	if status := repo.Git("status", "--short"); status != "" {
		t.Errorf("left behind: %s", status)
	}
	if err := found.Decide(key, "", ""); err != nil {
		t.Fatal(err)
	}
	if got := repo.Read("gift.sh"); got != text {
		t.Errorf("after undo: %q", got)
	}
}

func TestNeverOverwritesNewerWork(t *testing.T) {
	repo, found := open(t)
	repo.Write(map[string]string{"cart.sh": strings.Replace(cart, "free", "5", 1)})
	key := run(t, found).Pieces[0].Key
	newer := strings.Replace(cart, "free", "7", 1)
	repo.Write(map[string]string{"cart.sh": newer})
	if err := found.Decide(key, store.Out, ""); !errors.Is(err, project.ErrMoved) {
		t.Errorf("err = %v", err)
	}
	if got := repo.Read("cart.sh"); got != newer {
		t.Errorf("file changed:\n%s", got)
	}
	decisions, err := found.Store.Decisions()
	if err != nil || len(decisions) != 0 {
		t.Errorf("a refused choice was saved: %v, %v", decisions, err)
	}
}

func TestUndoStillWorksAfterANeighbourIsTakenOut(t *testing.T) {
	repo, found := open(t)
	// The test holds the middle line, so the lines around it are two pieces.
	changed := strings.Replace(cart, "  echo free\n", "  a=1\n  held=1\n  b=1\n  echo free\n", 1)
	repo.Write(map[string]string{"cart.sh": changed, "tests/run.sh": "grep -q held cart.sh || { echo 'not ok 1 - held'; exit 1; }\n"})
	var loose []string
	for _, piece := range run(t, found).Pieces {
		if piece.Verdict == check.Loose {
			loose = append(loose, piece.Key)
		}
	}
	if len(loose) != 2 {
		t.Fatalf("%d loose pieces", len(loose))
	}
	for _, key := range loose {
		if err := found.Decide(key, store.Out, ""); err != nil {
			t.Fatal(err)
		}
	}
	for _, key := range loose {
		if err := found.Decide(key, "", ""); err != nil {
			t.Fatal(err)
		}
	}
	if got := repo.Read("cart.sh"); got != changed {
		t.Errorf("after undo:\n%s", got)
	}
}

func TestARequestIsCoveredOnlyWhenATestNotices(t *testing.T) {
	repo, found := open(t)
	repo.Write(map[string]string{"cart.sh": strings.NewReplacer("free", "5", "echo end", "echo bye").Replace(cart)})
	piece := run(t, found).Pieces[0]
	if err := found.Decide(piece.Key, store.WantTest, " shipping costs 5 "); err != nil {
		t.Fatal(err)
	}
	if got := requests(t, found)[0]; got.Status != project.Asked || got.Note != "shipping costs 5" {
		t.Errorf("at first: %+v", got)
	}

	ship := `. ./cart.sh; [ "$(ship)" = 5 ] || { echo "not ok 1 - ship"; exit 1; }` + "\n"
	repo.Write(map[string]string{"tests/run.sh": ship})
	run(t, found)
	if got := requests(t, found)[0]; got.Status != project.Asked {
		t.Errorf("half covered: %+v", got)
	}

	repo.Write(map[string]string{"tests/run.sh": ship + `[ "$(end)" = bye ] || { echo "not ok 2 - end"; exit 1; }` + "\n"})
	run(t, found)
	if got := requests(t, found)[0]; got.Status != project.Covered || !slices.Equal(got.HeldBy, []string{"end", "ship"}) {
		t.Errorf("fully covered: %+v", got)
	}

	repo.Write(map[string]string{"cart.sh": cart + "x=1\n", "tests/run.sh": "sh -n cart.sh\n"})
	run(t, found)
	if got := requests(t, found)[0]; got.Status != project.Changed {
		t.Errorf("code removed: %+v", got)
	}
}

func TestOneCheckAtATime(t *testing.T) {
	repo, found := open(t)
	repo.Write(map[string]string{"cart.sh": strings.Replace(cart, "free", "5", 1)})
	unlock, err := found.Store.Lock()
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	if _, err := found.Check(context.Background(), project.Settings{Command: "true"}, nil); !errors.Is(err, store.ErrBusy) {
		t.Errorf("err = %v", err)
	}
}

func TestADeadCheckIsNotShownAsRunning(t *testing.T) {
	_, found := open(t)
	const noSuchProcess = 1 << 30
	if err := found.Store.SaveReport(check.Report{State: check.Running, PID: noSuchProcess}); err != nil {
		t.Fatal(err)
	}
	report, err := found.Store.Report()
	if err != nil || report.State != check.Stopped {
		t.Errorf("report %+v, err %v", report, err)
	}
}

func TestRemembersThatTheTestsCannotShare(t *testing.T) {
	t.Setenv("TEETER_HOME", t.TempDir())
	repo := testrepo.New(t, map[string]string{"a.sh": "a=1\n", "run.sh": "true\n"})
	repo.Write(map[string]string{"a.sh": "a=2\n"})
	found, err := project.Open(repo.Dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := found.Store.SaveReport(check.Report{IsAlone: true}); err != nil {
		t.Fatal(err)
	}
	report, err := found.Check(context.Background(), project.Settings{Command: "sh run.sh", Budget: time.Minute}, nil)
	if err != nil || !report.IsAlone {
		t.Errorf("got %v, %v", report.IsAlone, err)
	}
}
