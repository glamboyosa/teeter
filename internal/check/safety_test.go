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

func skipped(report check.Report) []string {
	var all []string
	for _, file := range report.Skipped {
		all = append(all, file.File+": "+file.Why)
	}
	return all
}

func link(t *testing.T, repo testrepo.Repo, target string) {
	t.Helper()
	path := filepath.Join(repo.Dir, "link.sh")
	if err := os.RemoveAll(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, path); err != nil {
		t.Fatal(err)
	}
}

func TestACheckNeverWritesThroughALink(t *testing.T) {
	repo := start(t)
	repo.Write(map[string]string{"real.sh": "precious=1\n", "other.sh": "other=1\n"})
	link(t, repo, filepath.Join(repo.Dir, "other.sh"))
	repo.Commit("link")
	link(t, repo, filepath.Join(repo.Dir, "real.sh"))
	repo.Write(map[string]string{"cart.sh": repo.Read("cart.sh") + "extra=1\n"})

	report := run(t, repo)

	if got := repo.Read("real.sh"); got != "precious=1\n" {
		t.Fatalf("real.sh is now %q", got)
	}
	if want := []string{"link.sh: symbolic link"}; !slices.Equal(skipped(report), want) {
		t.Errorf("skipped %q", skipped(report))
	}
}

func TestANewScriptStaysExecutable(t *testing.T) {
	repo := start(t)
	repo.Write(map[string]string{
		"tool.sh":      "#!/bin/sh\necho ok\n",
		"cart.sh":      strings.Replace(repo.Read("cart.sh"), "echo free", "echo untested", 1),
		"tests/run.sh": testScript + "[ \"$(./tool.sh)\" = ok ] || { echo 'not ok 2 - tool'; exit 1; }\n",
	})
	if err := os.Chmod(filepath.Join(repo.Dir, "tool.sh"), 0o755); err != nil {
		t.Fatal(err)
	}
	if got := verdicts(run(t, repo)); !slices.Contains(got, "loose echo untested") {
		t.Errorf("got %q", got)
	}
}

func TestNamesWhatItCannotJudge(t *testing.T) {
	repo := start(t)
	repo.Write(map[string]string{
		"src/build/plan.js": "export const plan = 2\n",
		"latin.sh":          "word=caf\xe9\n",
		"sub/file.sh":       "a=1\n",
	})
	sub := filepath.Join(repo.Dir, "sub")
	inner := testrepo.New(t, map[string]string{"a.sh": "a=1\n"})
	if err := os.RemoveAll(sub); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(inner.Dir, sub); err != nil {
		t.Fatal(err)
	}
	report := run(t, repo)
	for _, want := range []string{"src/build/plan.js: looks generated", "latin.sh: not UTF-8 text", "sub: submodule"} {
		if !slices.Contains(skipped(report), want) {
			t.Errorf("%q is missing from %q", want, skipped(report))
		}
	}
}

// Three lines wait inside a held block. None may be called held without a try.
func TestSaysWhenTimeRanOut(t *testing.T) {
	repo := start(t)
	repo.Write(map[string]string{
		"cart.sh":      strings.Replace(repo.Read("cart.sh"), "  echo 12\n", "  a=1\n  b=2\n  c=3\n  echo 22\n", 1),
		"tests/run.sh": "sleep 0.3\n" + strings.Replace(testScript, "= 12", "= 22", 1),
	})
	report, err := check.Run(context.Background(), check.Options{Dir: repo.Dir, Command: testCommand, Budget: 100 * time.Millisecond, Workers: 1})
	if err != nil {
		t.Fatal(err)
	}
	if report.Count(check.Untried) == 0 || report.Count(check.Waiting) > 0 {
		t.Errorf("got %q", verdicts(report))
	}
}

func TestCodeThatLooksLikeACommentOrACast(t *testing.T) {
	cases := map[string]struct{ name, before, after string }{
		"a line that starts with a star": {"a.js", "const a = b\nrun()\n", "const a = b\n  * rate\nrun()\n"},
		"text on a page":                 {"a.tsx", "const a = () => (\n  <p>Sign in as admin</p>\n)\n", "const a = () => (\n  <p>Sign in as owner</p>\n)\n"},
		"a renamed export":               {"a.ts", "export { a as b }\n", "export { a as c }\n"},
	}
	for name, test := range cases {
		t.Run(name, func(t *testing.T) {
			repo := testrepo.New(t, map[string]string{test.name: test.before})
			repo.Write(map[string]string{test.name: test.after})
			report, err := check.Run(context.Background(), check.Options{Dir: repo.Dir, Command: "true", Budget: time.Minute})
			if err != nil {
				t.Fatal(err)
			}
			if len(report.Pieces) != 1 {
				t.Errorf("%d pieces", len(report.Pieces))
			}
		})
	}
}

func TestDeepCodeStillFinishes(t *testing.T) {
	repo := start(t)
	block := "  echo 22\n"
	for range 8 {
		block = "  if true; then\n  :\n" + block + "  fi\n"
	}
	repo.Write(map[string]string{
		"cart.sh":      strings.Replace(repo.Read("cart.sh"), "  echo 12\n", block, 1),
		"tests/run.sh": strings.Replace(testScript, "= 12", "= 22", 1),
	})
	if report := run(t, repo); report.Count(check.Untried) > 0 {
		t.Errorf("got %q", verdicts(report))
	}
}

func TestTheSameEditInTwoPlacesIsTwoPieces(t *testing.T) {
	const twin = "log() {\n  echo a\n  echo b\n  echo c\n}\n\n"
	repo := testrepo.New(t, map[string]string{"cart.sh": twin + twin, "tests/run.sh": "true\n"})
	repo.Write(map[string]string{
		"cart.sh":      strings.ReplaceAll(twin+twin, "  echo b\n", "  echo b\n  audit=1\n") + "held=1\n",
		"tests/run.sh": "grep -q held cart.sh || { echo 'not ok 1 - held'; exit 1; }\n",
	})
	report := run(t, repo)
	if len(report.Pieces) != 3 || report.Pieces[0].Key == report.Pieces[1].Key {
		t.Errorf("%d pieces: %+v", len(report.Pieces), report.Pieces)
	}
}

func TestAMissingLastNewlineIsNotAPiece(t *testing.T) {
	repo := testrepo.New(t, map[string]string{"cart.sh": "a=1"})
	repo.Write(map[string]string{"cart.sh": "a=1\n"})
	report, err := check.Run(context.Background(), check.Options{Dir: repo.Dir, Command: "true", Budget: time.Minute})
	if err != nil || len(report.Pieces) != 0 {
		t.Errorf("%d pieces, err %v", len(report.Pieces), err)
	}
}
