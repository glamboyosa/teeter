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

// twoProjects has a shell script for each "npm test", so no dependency is needed.
func twoProjects(t *testing.T, rootTest, webTest string) testrepo.Repo {
	return testrepo.New(t, map[string]string{
		"package.json":     `{"scripts":{"test":"sh tests/run.sh"}}`,
		"tests/run.sh":     rootTest,
		"api.sh":           "port=1\n",
		"web/package.json": `{"scripts":{"test":"sh tests/run.sh"}}`,
		"web/tests/run.sh": webTest,
		"web/page.sh":      "title=a\nwidth=1\n",
	})
}

func auto(t *testing.T, dir string) check.Report {
	t.Helper()
	report, err := check.Run(context.Background(), check.Options{Dir: dir, Budget: time.Minute})
	if err != nil {
		t.Fatalf("%v\n%s", err, report.Output)
	}
	return report
}

func TestEachFileIsJudgedByEveryProjectAroundIt(t *testing.T) {
	repo := twoProjects(t,
		`. ./api.sh; . ./web/page.sh; [ "$width" -gt 0 ] && [ "$width" != 1 ] || [ "$title" = a ] || { echo "not ok 1 - root"; exit 1; }`,
		`. ./page.sh; [ "$title" = b ] || [ "$title" = a ] || { echo "not ok 1 - web"; exit 1; }`)
	repo.Write(map[string]string{
		"web/tests/run.sh": `. ./page.sh; [ "$title" = b ] || { echo "not ok 1 - web title"; exit 1; }`,
		"tests/run.sh":     `. ./web/page.sh; [ "$width" = 2 ] || { echo "not ok 1 - root width"; exit 1; }`,
		"web/page.sh":      "title=b\n\nwidth=2\nheight=3\n",
		"api.sh":           "port=2\n",
	})
	report := auto(t, repo.Dir)

	held := map[string]string{}
	for _, piece := range report.Pieces {
		held[strings.Join(piece.Added, " ")] = string(piece.Verdict) + " " + strings.Join(piece.HeldBy, ",")
	}
	want := map[string]string{"title=b  width=2": "held web title,root width", "height=3": "loose ", "port=2": "loose "}
	for line, verdict := range want {
		if held[line] != verdict {
			t.Errorf("%s: got %q, want %q (all: %v)", line, held[line], verdict, held)
		}
	}
	if report.Command != "npm test && (cd web && npm test)" && report.Command != "(cd web && npm test) && npm test" {
		t.Errorf("command = %q", report.Command)
	}
}

func TestACheckInOneProjectUsesOnlyItsTests(t *testing.T) {
	repo := twoProjects(t, "exit 1", "true")
	repo.Write(map[string]string{"web/page.sh": "title=b\nwidth=1\n"})
	report := auto(t, repo.Dir+"/web")
	if want := []string{"loose title=b"}; !slices.Equal(verdicts(report), want) || report.Command != "npm test" {
		t.Errorf("got %q from %q", verdicts(report), report.Command)
	}
}

func TestOneFailingProjectDoesNotStopTheOthers(t *testing.T) {
	repo := twoProjects(t, "true", "exit 1")
	repo.Write(map[string]string{"web/page.sh": "title=b\nwidth=1\n", "api.sh": "port=2\n"})
	report := auto(t, repo.Dir)
	if want := []string{"loose port=2"}; !slices.Equal(verdicts(report), want) {
		t.Errorf("got %q, want %q", verdicts(report), want)
	}
	if len(report.Skipped) != 1 || report.Skipped[0].File != "web/page.sh" || !strings.Contains(report.Skipped[0].Why, "already fail") {
		t.Errorf("skipped %v", report.Skipped)
	}

	repo.Write(map[string]string{"api.sh": "port=1\n"})
	if _, err := check.Run(context.Background(), check.Options{Dir: repo.Dir, Budget: time.Minute}); !errors.Is(err, check.ErrTestsFail) {
		t.Errorf("got %v", err)
	}
}

func TestIgnoresWhatTheProjectAsksFor(t *testing.T) {
	repo := start(t)
	repo.Write(map[string]string{
		".gitignore":    "*\n!*.sh\n!*/\n!.teeterignore\n!config.yml\n",
		".teeterignore": "site/*\n!site/kept.sh\ngen/\n",
		"gen/deep/a.sh": "a=1\n",
		"site/page.sh":  "a=1\n",
		"site/kept.sh":  "b=1\n",
		"config.yml":    "c: 1\n",
	})
	if got, want := verdicts(run(t, repo)), []string{"loose b=1"}; !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestSaysWhenThereAreNoTests(t *testing.T) {
	repo := start(t)
	repo.Write(map[string]string{"cart.sh": "total() {\n  echo 1\n}\n"})
	if _, err := check.Run(context.Background(), check.Options{Dir: repo.Dir}); !errors.Is(err, check.ErrNoTests) {
		t.Errorf("got %v", err)
	}
}

func TestNewTestsCountForTheLastCommit(t *testing.T) {
	for _, scope := range []string{"", "HEAD"} {
		repo := start(t)
		repo.Write(map[string]string{"cart.sh": strings.Replace(cart, "free", "5", 1)})
		repo.Commit("ship for 5")
		options := check.Options{Dir: repo.Dir, Range: scope, Command: testCommand, Budget: time.Minute}
		report, err := check.Run(context.Background(), options)
		if want := []string{"loose echo 5"}; err != nil || !slices.Equal(verdicts(report), want) {
			t.Fatalf("got %q, %v", verdicts(report), err)
		}

		repo.Write(map[string]string{"tests/run.sh": testScript + `[ "$(ship)" = 5 ] || { echo "not ok 2 - ship"; exit 1; }` + "\n"})
		report, err = check.Run(context.Background(), options)
		if want := []string{"held echo 5"}; err != nil || !slices.Equal(verdicts(report), want) {
			t.Errorf("%q: got %q, %v", scope, verdicts(report), err)
		}
	}
}

func TestSaysWhenNoTestRan(t *testing.T) {
	repo := twoProjects(t, "echo '# tests 0'", "echo '# tests 0'; exit 1")
	repo.Write(map[string]string{"web/page.sh": "title=b\nwidth=1\n"})
	if _, err := check.Run(context.Background(), check.Options{Dir: repo.Dir, Budget: time.Minute}); !errors.Is(err, check.ErrNoneRan) {
		t.Errorf("got %v", err)
	}

	// The tests of the project above still count.
	repo.Write(map[string]string{"tests/run.sh": "true"})
	if report := auto(t, repo.Dir); report.Count(check.Loose) != 1 {
		t.Errorf("got %q", verdicts(report))
	}
}

func TestBringsTheIgnoredFilesThatTestsNeed(t *testing.T) {
	repo := testrepo.New(t, map[string]string{
		"cart.sh":          cart,
		".gitignore":       ".env\nnode_modules\nsecret\n",
		".worktreeinclude": ".env\n",
		"tests/run.sh":     `[ -f .env ] && [ ! -f secret ] || { echo "not ok 1 - env"; exit 1; }` + "\n",
	})
	repo.Write(map[string]string{".env": "a=1\n", "secret": "b=1\n", "node_modules/x/.env": "mine\n", "cart.sh": strings.Replace(cart, "free", "5", 1)})
	run(t, repo)
	if repo.Read("node_modules/x/.env") != "mine\n" {
		t.Error("it wrote into the real node_modules")
	}
}

func TestANewIgnoredFileMeansANewAnswer(t *testing.T) {
	repo := testrepo.New(t, map[string]string{
		"cart.sh":          cart,
		".gitignore":       ".env\n",
		".worktreeinclude": ".env\n",
		"tests/run.sh":     `[ -f .env ] || exit 0; . ./cart.sh; [ "$(ship)" = 5 ] || { echo "not ok 1 - ship"; exit 1; }` + "\n",
	})
	repo.Write(map[string]string{"cart.sh": strings.Replace(cart, "free", "5", 1)})
	saved := memory{}
	for _, want := range []string{"loose echo 5", "held echo 5"} {
		report, err := check.Run(context.Background(), check.Options{Dir: repo.Dir, Command: testCommand, Budget: time.Minute, Remember: saved})
		if err != nil || !slices.Equal(verdicts(report), []string{want}) {
			t.Errorf("got %q, %v, want %q", verdicts(report), err, want)
		}
		repo.Write(map[string]string{".env": "a=1\n"})
	}
}
