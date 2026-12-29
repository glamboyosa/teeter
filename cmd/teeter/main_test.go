package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"io"
	"os"
	"strings"
	"testing"

	"github.com/glamboyosa/teeter/internal/check"
	"github.com/glamboyosa/teeter/internal/project"
	"github.com/glamboyosa/teeter/internal/testrepo"
)

// capture runs teeter in dir and returns what it printed to standard output.
func capture(t *testing.T, dir string, args ...string) (string, error) {
	t.Helper()
	t.Chdir(dir)
	read, write, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	real := os.Stdout
	os.Stdout = write
	defer func() { os.Stdout = real }()
	printed := make(chan string)
	go func() {
		raw, _ := io.ReadAll(read)
		printed <- string(raw)
	}()
	runErr := run(context.Background(), args)
	write.Close()
	return <-printed, runErr
}

func shop(t *testing.T) testrepo.Repo {
	t.Helper()
	t.Setenv("TEETER_HOME", t.TempDir())
	repo := testrepo.New(t, map[string]string{"cart.sh": "ship() {\n  echo free\n}\n"})
	repo.Write(map[string]string{"cart.sh": "ship() {\n  echo 5\n}\n"})
	return repo
}

func TestPrintsLoosePieces(t *testing.T) {
	out, err := capture(t, shop(t).Dir, "--test", "sh -n cart.sh")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"1 of 1 pieces are loose", "cart.sh", "line 2", "+   echo 5"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
	if strings.Contains(out, "\x1b[") {
		t.Error("colour codes in piped output")
	}
}

func TestStrictFailsOnlyWhenSomethingIsLoose(t *testing.T) {
	repo := shop(t)
	if _, err := capture(t, repo.Dir, "--strict", "--test", "sh -n cart.sh"); !errors.Is(err, errLoose) {
		t.Errorf("err = %v", err)
	}
	if _, err := capture(t, repo.Dir, "--strict", "--test", "grep -q 5 cart.sh"); err != nil {
		t.Errorf("err = %v", err)
	}
}

func TestJSONIsOnlyJSON(t *testing.T) {
	out, err := capture(t, shop(t).Dir, "HEAD", "--json", "--test", "sh -n cart.sh")
	if err != nil {
		t.Fatal(err)
	}
	var report check.Report
	if err := json.Unmarshal([]byte(out), &report); err != nil {
		t.Fatalf("%v in:\n%s", err, out)
	}
	if report.State != check.Done {
		t.Errorf("state %s", report.State)
	}
}

func TestForgetDeletesWhatWasSaved(t *testing.T) {
	repo := shop(t)
	if _, err := capture(t, repo.Dir, "--test", "true"); err != nil {
		t.Fatal(err)
	}
	if _, err := capture(t, repo.Dir, "forget"); err != nil {
		t.Fatal(err)
	}
	left, err := os.ReadDir(os.Getenv("TEETER_HOME"))
	if err != nil || len(left) != 0 {
		t.Errorf("left %v, err %v", left, err)
	}
}

// The checks of a connected agent use the command, so it must last.
func TestRemembersTheTestCommandUntilToldToForget(t *testing.T) {
	repo := shop(t)
	found, err := project.Open(repo.Dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, step := range []struct {
		args []string
		want string
	}{
		{[]string{"--test", "sh -n cart.sh"}, "sh -n cart.sh"},
		{[]string{"--json"}, "sh -n cart.sh"},
		{[]string{"--test", ""}, ""},
	} {
		_, _ = capture(t, repo.Dir, step.args...) // without a command this project has no tests
		if got, err := found.Store.Command(repo.Dir); err != nil || got != step.want {
			t.Errorf("after %q: %q, %v", step.args, got, err)
		}
	}
}

func TestRangeMayComeBeforeOrAfterFlags(t *testing.T) {
	for _, args := range [][]string{{"main...HEAD", "--json"}, {"--json", "main...HEAD"}} {
		flags := flag.NewFlagSet("", flag.ContinueOnError)
		asJSON := flags.Bool("json", false, "")
		got, err := parse(flags, args)
		if err != nil || got != "main...HEAD" || !*asJSON {
			t.Errorf("%q: %q, %v, %v", args, got, *asJSON, err)
		}
	}
	flags := flag.NewFlagSet("", flag.ContinueOnError)
	if _, err := parse(flags, []string{"a", "b"}); err == nil {
		t.Error("two ranges were accepted")
	}
}

func TestReportWithNothingToPull(t *testing.T) {
	var out bytes.Buffer
	printReport(style{}, &out, check.Report{Label: "main"})
	if !strings.Contains(out.String(), "Nothing to pull") {
		t.Errorf("got %s", out.String())
	}
}
