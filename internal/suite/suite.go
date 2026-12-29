// Package suite runs a project's own tests and works out what failed.
package suite

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"time"
)

// Outcome is what one test run says about the code it ran against.
type Outcome string

const (
	Passed   Outcome = "passed"
	Failed   Outcome = "failed"   // at least one test noticed
	Broken   Outcome = "broken"   // the code did not build or load, so no test had a say
	TimedOut Outcome = "timedout" // ran far longer than the untouched change
)

// Result is one run of the test command.
type Result struct {
	Outcome Outcome
	Tests   []string // names of failing tests, when the runner prints them
	Tail    string   // last lines of output
	Took    time.Duration
}

// Suite is a test command and the folder it runs in, relative to the project.
type Suite struct {
	Command string
	Dir     string
	Env     []string
}

// Detect finds the usual test command for the project in dir.
func Detect(dir string) string {
	has := func(name string) bool {
		_, err := os.Stat(filepath.Join(dir, name))
		return err == nil
	}
	switch {
	case has("go.mod"):
		return "go test ./..."
	case has("package.json"):
		return detectNode(dir, has)
	case has("Cargo.toml"):
		return "cargo test"
	case has("pyproject.toml"), has("pytest.ini"), has("setup.py"), has("setup.cfg"), has("tox.ini"):
		if has(".venv/bin/python") {
			return ".venv/bin/python -m pytest -q"
		}
		return "python3 -m pytest -q"
	case has("mix.exs"):
		return "mix test"
	case has("Gemfile") && has("spec"):
		return "bundle exec rspec"
	}
	return ""
}

func detectNode(dir string, has func(string) bool) string {
	raw, err := os.ReadFile(filepath.Join(dir, "package.json"))
	if err != nil {
		return ""
	}
	var manifest struct {
		Scripts map[string]string `json:"scripts"`
	}
	if json.Unmarshal(raw, &manifest) != nil || manifest.Scripts["test"] == "" {
		return ""
	}
	switch {
	case has("pnpm-lock.yaml"):
		return "pnpm test"
	case has("bun.lock"), has("bun.lockb"):
		return "bun run test"
	case has("yarn.lock"):
		return "yarn test"
	}
	return "npm test"
}

// Run runs the suite in root and stops it after limit.
func (s Suite) Run(ctx context.Context, root string, limit time.Duration) (Result, error) {
	runCtx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()

	command, goEvents := s.Command, false
	if strings.HasPrefix(command, "go test") && !strings.Contains(command, "-json") {
		command, goEvents = strings.Replace(command, "go test", "go test -json", 1), true
	}
	cmd := exec.CommandContext(runCtx, "sh", "-c", command)
	cmd.Dir = filepath.Join(root, s.Dir)
	cmd.Env = append(cleanEnv(), "CI=1", "NO_COLOR=1", "FORCE_COLOR=0", "PYTHONDONTWRITEBYTECODE=1")
	cmd.Env = append(cmd.Env, s.Env...)
	var output bytes.Buffer
	cmd.Stdout, cmd.Stderr = &output, &output
	// Test runners start workers. Stopping only the shell would leave them behind.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = 2 * time.Second

	start := time.Now()
	err := cmd.Run()
	if cmd.Process != nil {
		// A test may leave a server running. The group is often gone already.
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	}
	result := Result{Took: time.Since(start)}
	if ctx.Err() != nil {
		return result, ctx.Err()
	}
	text := output.String()
	if goEvents {
		text, result.Tests = readGoEvents(text)
	} else {
		text = ansi.ReplaceAllString(text, "")
		result.Tests = failingTests(text)
	}
	result.Tail = tail(text, 30)

	var exit *exec.ExitError
	switch {
	case runCtx.Err() != nil:
		result.Outcome = TimedOut
	case err == nil, errors.Is(err, exec.ErrWaitDelay): // it passed and left a process behind
		result.Outcome, result.Tests = Passed, nil
	case !errors.As(err, &exit):
		return result, err
	case broke(text, result.Tests):
		result.Outcome, result.Tests = Broken, nil
	default:
		result.Outcome = Failed
	}
	return result, nil
}

// cleanEnv drops variables that would make git commands in tests act on the
// user's repository instead of the sandbox.
func cleanEnv() []string {
	var env []string
	for _, pair := range os.Environ() {
		if !strings.HasPrefix(pair, "GIT_") {
			env = append(env, pair)
		}
	}
	return env
}

// readGoEvents turns "go test -json" output into the failing tests and the
// output that belongs to them. The rest is noise from tests that passed.
func readGoEvents(raw string) (text string, failed []string) {
	type owner struct{ Package, Test string }
	var output strings.Builder
	pending := map[owner]string{}
	for _, line := range strings.Split(raw, "\n") {
		var event struct{ Action, Package, Test, Output string }
		if json.Unmarshal([]byte(line), &event) != nil {
			output.WriteString(line + "\n")
			continue
		}
		from := owner{event.Package, event.Test}
		switch event.Action {
		case "output", "build-output":
			if !strings.HasPrefix(event.Output, "=== ") {
				pending[from] += event.Output
			}
		case "fail":
			output.WriteString(pending[from])
			if event.Test != "" {
				failed = append(failed, event.Test)
			}
		}
	}
	// A build error belongs to no package that finished, so it is still here.
	for from, left := range pending {
		if from == (owner{}) {
			output.WriteString(left)
		}
	}
	return output.String(), withoutParents(failed)
}

// withoutParents drops TestX when TestX/case is also listed.
func withoutParents(names []string) []string {
	var leaves []string
	for _, name := range names {
		isParent := false
		for _, other := range names {
			isParent = isParent || strings.HasPrefix(other, name+"/")
		}
		if !isParent {
			leaves = append(leaves, name)
		}
	}
	return leaves
}

var ansi = regexp.MustCompile(`\x1b\[[0-9;?]*[A-Za-z]`)

// failureLines match how common runners print one failed test.
var failureLines = []*regexp.Regexp{
	regexp.MustCompile(`(?m)^\s*FAIL\s+(?:\|[^|]+\|\s*)?(\S+ > .+?)(?:\s+\d+ms)?$`), // vitest
	regexp.MustCompile(`(?m)^\s*● (.+ › .+)$`),                                      // jest
	regexp.MustCompile(`(?m)^\s*● ([^›\n]+)$`),                                      // jest, no describe block
	regexp.MustCompile(`(?m)^\s*✖ (.+?) \([\d.]+m?s\)$`),                            // node:test
	regexp.MustCompile(`(?m)^\s*not ok \d+ - (.+)$`),                                // TAP
	regexp.MustCompile(`(?m)^\(fail\) (.+?)(?: \[[\d.]+m?s\])?$`),                   // bun
	regexp.MustCompile(`(?m)^FAILED (\S+::.+?)(?: - .*)?$`),                         // pytest
	regexp.MustCompile(`(?m)^test (\S+) \.\.\. FAILED$`),                            // cargo
	regexp.MustCompile(`(?m)^rspec \S+ # (.+)$`),                                    // rspec
	regexp.MustCompile(`(?m)^\s+\d+\) test (.+ \(\S+\))$`),                          // ExUnit
}

func failingTests(text string) []string {
	var names []string
	seen := map[string]bool{}
	for _, pattern := range failureLines {
		for _, match := range pattern.FindAllStringSubmatch(text, -1) {
			name := strings.TrimSpace(match[1])
			if !seen[name] {
				seen[name] = true
				names = append(names, name)
			}
		}
	}
	return names
}

var buildFailure = regexp.MustCompile(`\[build failed\]|\[setup failed\]|could not compile|SyntaxError|error TS\d+|Transform failed|Failed to resolve import|Cannot find module|ERR_MODULE_NOT_FOUND|errors? during collection|CompileError`)

var testFile = regexp.MustCompile(`^\S+\.\w+$`)

// broke reports a run that failed before any single test could judge it.
func broke(text string, tests []string) bool {
	for _, name := range tests {
		if !testFile.MatchString(name) {
			return false
		}
	}
	return buildFailure.MatchString(text)
}

func tail(text string, count int) string {
	lines := strings.Split(strings.TrimSpace(text), "\n")
	if len(lines) > count {
		lines = lines[len(lines)-count:]
	}
	return strings.Join(lines, "\n")
}
