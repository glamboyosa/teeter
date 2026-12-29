package mcpserver

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/glamboyosa/teeter/internal/project"
	"github.com/glamboyosa/teeter/internal/store"
	"github.com/glamboyosa/teeter/internal/testrepo"
)

func connect(t *testing.T, dir string) func(name string, args map[string]any) string {
	t.Helper()
	ctx := context.Background()
	mine, theirs := mcp.NewInMemoryTransports()
	s := &server{dir: dir, settings: project.Settings{Command: "sh tests/run.sh", Budget: time.Minute, Workers: 1}, runs: map[string]*run{}}
	if _, err := s.build(ctx, "test").Connect(ctx, mine, nil); err != nil {
		t.Fatal(err)
	}
	session, err := mcp.NewClient(&mcp.Implementation{Name: "agent"}, nil).Connect(ctx, theirs, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { session.Close() })
	return func(name string, args map[string]any) string {
		t.Helper()
		result, err := session.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
		if err != nil {
			t.Fatal(err)
		}
		return result.Content[0].(*mcp.TextContent).Text
	}
}

// The loop the tool exists for: the agent checks, a person asks for a test,
// the agent writes it, and a new check proves it.
func TestAgentAndPersonWorkTogether(t *testing.T) {
	t.Setenv("TEETER_HOME", t.TempDir())
	repo := testrepo.New(t, map[string]string{"cart.sh": "ship() {\n  echo free\n}\n", "tests/run.sh": "sh -n cart.sh\n"})
	repo.Write(map[string]string{"cart.sh": "ship() {\n  echo 5\n}\n"})
	call := connect(t, repo.Dir)

	if got := call("check_result", nil); !strings.Contains(got, "call check_change") {
		t.Errorf("before any check: %s", got)
	}
	if got := call("check_change", nil); !strings.Contains(got, "1 of 1 pieces") || !strings.Contains(got, "+  echo 5") {
		t.Fatalf("check_change: %s", got)
	}
	if got := call("requested_tests", nil); got != "Nobody has asked for a test." {
		t.Errorf("requested_tests: %s", got)
	}

	found, err := project.Open(repo.Dir)
	if err != nil {
		t.Fatal(err)
	}
	report, err := found.Store.Report()
	if err != nil {
		t.Fatal(err)
	}
	if err := found.Decide(report.Pieces[0].Key, store.WantTest, "shipping is 5"); err != nil {
		t.Fatal(err)
	}
	if got := call("requested_tests", nil); !strings.Contains(got, "WRITE A TEST for cart.sh:2") || !strings.Contains(got, "shipping is 5") {
		t.Errorf("requested_tests: %s", got)
	}

	repo.Write(map[string]string{"tests/run.sh": `. ./cart.sh; [ "$(ship)" = 5 ] || { echo "not ok 1 - ship"; exit 1; }` + "\n"})
	if got := call("check_change", nil); !strings.Contains(got, "0 of 1 pieces") {
		t.Errorf("after the test: %s", got)
	}
	if got := call("requested_tests", nil); !strings.Contains(got, "COVERED cart.sh:2, by ship") {
		t.Errorf("requested_tests: %s", got)
	}
}

func TestAgentSeesWhyTestsFail(t *testing.T) {
	t.Setenv("TEETER_HOME", t.TempDir())
	repo := testrepo.New(t, map[string]string{"cart.sh": "a=1\n", "tests/run.sh": "echo 'not ok 1 - tax is 12'; exit 1\n"})
	repo.Write(map[string]string{"cart.sh": "a=2\n"})
	if got := connect(t, repo.Dir)("check_change", nil); !strings.Contains(got, "tax is 12") {
		t.Errorf("got %s", got)
	}
}

func TestProjectsDoNotMix(t *testing.T) {
	t.Setenv("TEETER_HOME", t.TempDir())
	project := func(text string) string {
		repo := testrepo.New(t, map[string]string{"cart.sh": "a=1\n", "tests/run.sh": "sh -n cart.sh\n"})
		repo.Write(map[string]string{"cart.sh": text})
		return repo.Dir
	}
	first, second := project("a=first\n"), project("a=second\n")
	call := connect(t, first)

	if got := call("check_change", map[string]any{"range": "nope"}); !strings.Contains(got, "nope") {
		t.Errorf("a bad range: %s", got)
	}
	if got := call("check_change", map[string]any{"dir": second}); !strings.Contains(got, "a=second") {
		t.Errorf("second project: %s", got)
	}
	if got := call("check_result", map[string]any{"dir": second}); !strings.Contains(got, "a=second") {
		t.Errorf("second project, later: %s", got)
	}
	if got := call("check_change", nil); !strings.Contains(got, "a=first") {
		t.Errorf("first project: %s", got)
	}
}

func TestShowsTheResultOfACheckStartedElsewhere(t *testing.T) {
	t.Setenv("TEETER_HOME", t.TempDir())
	repo := testrepo.New(t, map[string]string{"cart.sh": "a=1\n"})
	repo.Write(map[string]string{"cart.sh": "a=2\n"})
	found, err := project.Open(repo.Dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := found.Check(t.Context(), project.Settings{Command: "true", Budget: time.Minute}, nil); err != nil {
		t.Fatal(err)
	}
	unlock, err := found.Store.Lock()
	if err != nil {
		t.Fatal(err)
	}
	call := connect(t, repo.Dir)
	if got := call("check_change", nil); !strings.Contains(got, "another check") || strings.Contains(got, "a=2") {
		t.Errorf("while another check runs: %s", got)
	}
	unlock()
	if got := call("check_result", nil); !strings.Contains(got, "a=2") {
		t.Errorf("got %s", got)
	}
}
