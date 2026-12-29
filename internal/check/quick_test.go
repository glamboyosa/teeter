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
	"github.com/glamboyosa/teeter/internal/suite"
	"github.com/glamboyosa/teeter/internal/testrepo"
)

// quickly makes a project whose related tests run the script quick, while the
// whole suite runs quick and then full.
func quickly(t *testing.T, files map[string]string, quick, full string) testrepo.Repo {
	check.AlwaysUseRelated(t)
	files[".gitignore"] = "node_modules\n"
	files["package.json"] = `{"scripts":{"test":"jest"}}`
	repo := testrepo.New(t, files)
	repo.Write(map[string]string{"node_modules/.bin/jest": `#!/bin/sh
case "$*" in *--findRelatedTests*) is_quick=1 ;; *) is_quick= ; sleep 0.2 ;; esac
` + quick + `
[ $is_quick ] && exit 0
` + full + "\n"})
	if err := os.Chmod(filepath.Join(repo.Dir, "node_modules/.bin/jest"), 0o755); err != nil {
		t.Fatal(err)
	}
	return repo
}

// memory is a check.Memory that a test can look into.
type memory map[string]suite.Result

func (m memory) Load(string)                             {}
func (m memory) Get(key string) (suite.Result, bool)     { result, ok := m[key]; return result, ok }
func (m memory) Put(_, key string, r suite.Result) error { m[key] = r; return nil }

func TestANewFileIsSplitWhenOnlyTheFullTestsHoldIt(t *testing.T) {
	repo := quickly(t, map[string]string{"a.sh": "a=1\n"}, "",
		`. ./calc.sh; [ "$(add)" = 1 ] || { echo "not ok 1 - add"; exit 1; }`)
	repo.Write(map[string]string{"calc.sh": "add() {\n  echo 1\n}\n\nsub() {\n  echo 2\n}\n"})
	report := auto(t, repo.Dir)
	if want := []string{"held add() {   echo 1 }", "loose sub() {   echo 2 }"}; !slices.Equal(verdicts(report), want) {
		t.Errorf("got %q, want %q", verdicts(report), want)
	}
}

func TestFilesThatMustAgreeDoNotVouchForEachOther(t *testing.T) {
	repo := quickly(t, map[string]string{"unit.sh": "unit=1\n", "want.sh": "want=1\n"}, "",
		`. ./unit.sh; . ./want.sh; [ $unit = $want ] || { echo "not ok 1 - agree"; exit 1; }`)
	repo.Write(map[string]string{"unit.sh": "unit=2\n", "want.sh": "want=2\n"})
	report := auto(t, repo.Dir)
	if want := []string{"held unit=2", "held want=2"}; !slices.Equal(verdicts(report), want) {
		t.Errorf("got %q, want %q", verdicts(report), want)
	}
}

func TestNothingIsLooseBeforeTheFullTestsAgree(t *testing.T) {
	repo := quickly(t, map[string]string{"a.sh": "a=1\n\nb=1\n"}, "",
		`. ./a.sh; [ $a = 2 ] || { echo "not ok 1 - a"; exit 1; }`)
	repo.Write(map[string]string{"a.sh": "a=2\n\nb=2\n"})
	_, err := check.Run(context.Background(), check.Options{Dir: repo.Dir, Budget: time.Minute, Changed: func(report check.Report) {
		if slices.Contains(verdicts(report), "loose a=2") {
			t.Error("a=2 was called loose")
		}
	}})
	if err != nil {
		t.Fatal(err)
	}
}

func TestAFinishedCheckIsRememberedAndAnUnclearOneIsNot(t *testing.T) {
	repo := quickly(t, map[string]string{"a.sh": "a=1\n\nb=1\n"}, "",
		`. ./a.sh; [ $a = 2 ] || { echo "not ok 1 - a"; exit 1; }`)
	repo.Write(map[string]string{"a.sh": "a=2\n\nb=2\n"})
	saved := memory{}
	options := check.Options{Dir: repo.Dir, Budget: time.Minute, Remember: saved}
	want := []string{"held a=2", "loose b=2"}
	for range 2 {
		report, err := check.Run(context.Background(), options)
		if err != nil || !slices.Equal(verdicts(report), want) {
			t.Fatalf("got %q, %v, want %q", verdicts(report), err, want)
		}
	}

	for key := range saved {
		delete(saved, key)
	}
	options.Budget = -time.Second
	report, err := check.Run(context.Background(), options)
	if err != nil || report.Count(check.Untried) != 2 {
		t.Errorf("got %q, %v", verdicts(report), err)
	}

	state := filepath.Join(t.TempDir(), "failed")
	flaky := testrepo.New(t, map[string]string{"cart.sh": cart, "tests/run.sh": testScript})
	flaky.Write(map[string]string{
		"cart.sh":      strings.Replace(cart, "free", "5", 1),
		"tests/run.sh": testScript + `[ "$(ship)" = 5 ] || [ -f ` + state + ` ] || { touch ` + state + `; echo "not ok 2 - ship"; exit 1; }` + "\n",
	})
	saved = memory{}
	report, err = check.Run(context.Background(), check.Options{Dir: flaky.Dir, Command: testCommand, Budget: time.Minute, Remember: saved, Changed: func(report check.Report) {
		if report.Pulls == 1 && report.State == check.Running && report.Current == "" {
			os.Remove(state)
		}
	}})
	// Only the pull of the whole change is worth keeping.
	if err != nil || report.Count(check.Unclear) != 1 || len(saved) != 1 {
		t.Errorf("got %q, %v, remembered %v", verdicts(report), err, saved)
	}
}

// The linker leaves Foo out of the test, so its binary stays the same, although
// the test starts a tool that uses Foo.
func TestAGoFunctionThatOnlyAStartedProgramUses(t *testing.T) {
	repo := testrepo.New(t, map[string]string{
		"go.mod":       "module shop\n\ngo 1.21\n",
		"lib/lib.go":   "package lib\n\nfunc Bar() int { return 1 }\n\nfunc Foo() string {\n\treturn \"\"\n}\n\nfunc Idle() {\n\tprintln(1)\n\tprintln(1)\n}\n",
		"tool/main.go": "package main\n\nimport \"shop/lib\"\n\nfunc main() { println(lib.Foo()) }\n",
		"shop_test.go": `package shop

import (
	"os/exec"
	"strings"
	"testing"

	"shop/lib"
)

func TestTool(t *testing.T) {
	out, _ := exec.Command("go", "run", "./tool").CombinedOutput()
	if lib.Bar() != 1 || !strings.Contains(string(out), "hi") {
		t.Fatal(string(out))
	}
}
`,
	})
	repo.Write(map[string]string{"lib/lib.go": strings.NewReplacer(`return ""`, `return "hi"`, "println(1)", "println(2)").Replace(repo.Read("lib/lib.go"))})
	report := auto(t, repo.Dir)
	if want := []string{`held return "hi"`, `loose println(2) 	println(2)`}; !slices.Equal(verdicts(report), want) {
		t.Errorf("got %q, want %q", verdicts(report), want)
	}
}

// The second test file only fails after the first, so alone it proves nothing.
func TestTheLastFailingTestFileGoesFirst(t *testing.T) {
	log := filepath.Join(t.TempDir(), "log")
	repo := quickly(t, map[string]string{"a.sh": "a=1\n\nb=1\n\nc=1\n", "a.test.js": "a", "b.test.js": "b"},
		`echo "$*" >> `+log+`; . ./a.sh
case "$*" in *a.test.js*) [ $a$c = 22 ] && exit 0 ;; *b.test.js*) exit 0 ;; esac`,
		`[ $a$c = 22 ] || { echo "FAIL ./a.test.js"; echo "  ● a and c"; exit 1; }
[ $b = 2 ] || { echo "FAIL ./b.test.js"; echo "  ● b"; exit 1; }`)
	repo.Write(map[string]string{"a.sh": "a=2\n\nb=2\n\nc=2\n"})
	report := auto(t, repo.Dir)
	if want := []string{"held a=2", "held b=2", "held c=2"}; !slices.Equal(verdicts(report), want) {
		t.Errorf("got %q, want %q", verdicts(report), want)
	}
	if raw, err := os.ReadFile(log); err != nil || !strings.Contains(string(raw), "--runTestsByPath ./a.test.js") {
		t.Errorf("ran %s, %v", raw, err)
	}
}

// Go cannot see that this test reads the tool. The bigger piece goes first and
// passes, so the cache would then say that the tool still works.
func TestGoTestsThatStartAProgramAreNotAnsweredFromTheCache(t *testing.T) {
	repo := testrepo.New(t, map[string]string{
		"go.mod":       "module shop\n\ngo 1.21\n",
		"tool/main.go": "package main\n\nfunc main() {\n}\n\nfunc idle() {\n\tprintln(1)\n\tprintln(1)\n}\n",
		"shop_test.go": `package shop

import (
	"os/exec"
	"strings"
	"testing"
)

func TestTool(t *testing.T) {
	out, _ := exec.Command("go", "run", "./tool").CombinedOutput()
	if !strings.Contains(string(out), "hi") {
		t.Fatal(string(out))
	}
}
`,
	})
	repo.Write(map[string]string{"tool/main.go": "package main\n\nfunc main() {\n\tprintln(\"hi\")\n}\n\nfunc idle() {\n\tprintln(2)\n\tprintln(2)\n}\n"})
	report := auto(t, repo.Dir)
	want := []string{`held println("hi")`, `loose println(2) 	println(2)`}
	if !slices.Equal(verdicts(report), want) {
		t.Errorf("got %q, want %q", verdicts(report), want)
	}
}

func TestEditsThatNeedEachOtherAreNotLoose(t *testing.T) {
	repo := quickly(t, map[string]string{"a.sh": "a=1\n\nb=1\n\nc=1\n"}, "",
		`. ./a.sh; [ $a = $b ] && [ $c = 2 ] || { echo "not ok 1 - a and b agree"; exit 1; }`)
	repo.Write(map[string]string{"a.sh": "a=2\n\nb=2\n\nc=2\n"})
	report := auto(t, repo.Dir)
	if want := []string{"held a=2", "held b=2", "held c=2"}; !slices.Equal(verdicts(report), want) {
		t.Errorf("got %q, want %q", verdicts(report), want)
	}
}

func TestRelatedTestsThatFailBeforehandAreNotUsed(t *testing.T) {
	repo := quickly(t, map[string]string{"a.sh": "a=1\n\nb=1\n"},
		`[ $is_quick ] && { echo "not ok 1 - always"; exit 1; }`, "true")
	repo.Write(map[string]string{"a.sh": "a=2\n\nb=2\n"})
	if report := auto(t, repo.Dir); report.Count(check.Loose) != len(report.Pieces) {
		t.Errorf("got %q", verdicts(report))
	}
}

func TestATimeoutIsTriedTwiceAndForgotten(t *testing.T) {
	check.GiveUpQuickly(t)
	runs := filepath.Join(t.TempDir(), "runs")
	repo := testrepo.New(t, map[string]string{"cart.sh": cart, "tests/run.sh": testScript})
	repo.Write(map[string]string{
		"cart.sh":      strings.Replace(cart, "free", "5", 1),
		"tests/run.sh": testScript + `[ "$(ship)" = 5 ] || { echo x >> ` + runs + `; sleep 5; }` + "\n",
	})
	saved := memory{}
	report, err := check.Run(context.Background(), check.Options{Dir: repo.Dir, Command: testCommand, Budget: time.Minute, Remember: saved})
	if err != nil || report.Count(check.Held) != 1 || len(saved) != 0 {
		t.Errorf("got %q, %v, remembered %v", verdicts(report), err, saved)
	}
	// Once for the whole change, and twice for its only piece.
	if raw, err := os.ReadFile(runs); err != nil || strings.Count(string(raw), "x") != 3 {
		t.Errorf("ran %q, %v", raw, err)
	}
}

func TestAnotherBaseGetsItsOwnAnswer(t *testing.T) {
	script := `. ./a.sh; [ $a = 2 ] || { echo "not ok 1 - a"; exit 1; }`
	repo := testrepo.New(t, map[string]string{"a.sh": "a=1\n\nb=1\n\nc=1\n", "tests/run.sh": script})
	repo.Write(map[string]string{"a.sh": "a=2\n\nb=1\n\nc=1\n"})
	repo.Commit("a")
	repo.Write(map[string]string{"a.sh": "a=2\n\nb=2\n\nc=2\n"})
	repo.Commit("b and c")
	saved := memory{}
	for _, scope := range []struct {
		name string
		want []string
	}{
		{"HEAD", []string{"loose b=2"}}, // with c=2, in one piece
		{"HEAD~2..HEAD", []string{"held a=2", "loose b=2", "loose c=2"}},
	} {
		report, err := check.Run(context.Background(), check.Options{Dir: repo.Dir, Range: scope.name, Command: testCommand, Budget: time.Minute, Remember: saved})
		if err != nil || !slices.Equal(verdicts(report), scope.want) {
			t.Errorf("%s: got %q, %v, want %q", scope.name, verdicts(report), err, scope.want)
		}
	}
}
