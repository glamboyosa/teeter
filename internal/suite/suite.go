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
	"slices"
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
	Unclear  Outcome = "unclear"  // two runs of the same code disagreed
)

// Result is one run of the test command.
type Result struct {
	Outcome Outcome
	Tests   []string // names of failing tests, when the runner prints them
	Tail    string   // last lines of output
	Took    time.Duration
	Worked  time.Duration // processor time, more than Took when several cores were busy
	IsEmpty bool          // the runner says it found no test, whether or not it calls that a failure
	IsClash bool          // something else held a port or a database that the tests need
	Files   []string      // test files with a failure, when the runner prints them
	Cached  []string      // Go packages whose result came from Go's test cache
	Passed  []string      // Go packages that passed
}

// Suite is a test command and the folder it runs in, relative to the project.
type Suite struct {
	Command string
	Dir     string
	Env     []string
}

// Detect finds the usual test command for the project in a folder of root.
func Detect(root, folder string) string {
	dir := filepath.Join(root, folder)
	has := func(name string) bool {
		_, err := os.Stat(filepath.Join(dir, name))
		return err == nil
	}
	switch {
	case has("go.mod"):
		return "go test ./..."
	case has("package.json"):
		return detectNode(root, dir)
	case has("Cargo.toml"):
		return "cargo test"
	case usesPytest(dir):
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

// usesPytest looks for tests as well as a manifest, because many projects keep a
// pyproject.toml at the top only to set up a formatter.
func usesPytest(dir string) bool {
	isPython := false
	for _, name := range []string{"pytest.ini", "pyproject.toml", "setup.py", "setup.cfg", "tox.ini"} {
		text, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			continue
		}
		if isPython = true; name == "pytest.ini" || strings.Contains(string(text), "pytest") {
			return true
		}
	}
	if !isPython {
		return false
	}
	for _, pattern := range []string{"conftest.py", "test_*.py", "*/test_*.py", "*/*/test_*.py", "*/*/*/test_*.py", "*_test.py", "*/*_test.py", "*/*/*_test.py"} {
		if found, err := filepath.Glob(filepath.Join(dir, pattern)); err == nil && len(found) > 0 {
			return true
		}
	}
	return false
}

func detectNode(root, dir string) string {
	raw, err := os.ReadFile(filepath.Join(dir, "package.json"))
	if err != nil {
		return ""
	}
	var manifest struct {
		Scripts map[string]string `json:"scripts"`
	}
	if json.Unmarshal(raw, &manifest) != nil || manifest.Scripts["test"] == "" || strings.Contains(manifest.Scripts["test"], "no test specified") {
		return ""
	}
	// In a workspace, only the top folder has the lockfile.
	has := func(name string) bool {
		for at := dir; ; at = filepath.Dir(at) {
			if _, err := os.Stat(filepath.Join(at, name)); err == nil {
				return true
			}
			if at == root || at == filepath.Dir(at) {
				return false
			}
		}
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

// npmTest matches the commands that run the "test" script of package.json.
var npmTest = regexp.MustCompile(`^(npm|pnpm|yarn|bun)( run)? test$`)

// jsRunner reads a test script that is a plain call to Jest or Vitest. It returns
// false for anything else, because guessing could skip tests.
func (s Suite) jsRunner(root string) (runner string, flags []string, ok bool) {
	if !npmTest.MatchString(s.Command) {
		return "", nil, false
	}
	raw, err := os.ReadFile(filepath.Join(root, s.Dir, "package.json"))
	if err != nil {
		return "", nil, false
	}
	var manifest struct{ Scripts map[string]string }
	if json.Unmarshal(raw, &manifest) != nil {
		return "", nil, false
	}
	// A build before the tests can leave files behind that they then run.
	if manifest.Scripts["pretest"] != "" || manifest.Scripts["posttest"] != "" {
		return "", nil, false
	}
	words := strings.Fields(manifest.Scripts["test"])
	if len(words) == 0 || strings.ContainsAny(manifest.Scripts["test"], "&|;<>$`\"'") {
		return "", nil, false
	}
	runner, flags = words[0], words[1:]
	if runner == "vitest" && len(flags) > 0 && flags[0] == "run" {
		flags = flags[1:]
	}
	// The commands built from this bring their own.
	flags = slices.DeleteFunc(flags, func(flag string) bool { return flag == "--run" })
	for _, flag := range flags {
		// A bare word could be a filter, or the value of the flag before it.
		if !strings.HasPrefix(flag, "-") {
			return "", nil, false
		}
	}
	return runner, flags, runner == "vitest" || runner == "jest"
}

// calling returns a suite that calls a JavaScript test runner directly.
func (s Suite) calling(root string, words []string) Suite {
	binaries := []string{filepath.Join(root, s.Dir, "node_modules", ".bin"), filepath.Join(root, "node_modules", ".bin"), os.Getenv("PATH")}
	return Suite{
		Command: strings.Join(words, " "),
		Dir:     s.Dir,
		Env:     append(slices.Clone(s.Env), "PATH="+strings.Join(binaries, string(os.PathListSeparator))),
	}
}

func quote(path string) string { return "'" + strings.ReplaceAll(path, "'", `'\''`) + "'" }

// Related returns a suite that runs only the tests that import file, a path
// from root. For Go, that is the package of the file.
func (s Suite) Related(root, file string) (Suite, bool) {
	path, err := filepath.Rel(filepath.Join(root, s.Dir), filepath.Join(root, file))
	if err != nil {
		return Suite{}, false
	}
	if s.Command == "go test ./..." && strings.HasSuffix(file, ".go") {
		return Suite{Command: "go test " + quote("./"+filepath.Dir(path)), Dir: s.Dir, Env: s.Env}, true
	}
	runner, flags, ok := s.jsRunner(root)
	if !ok {
		return Suite{}, false
	}
	words := append([]string{"vitest", "related", "--run", "--passWithNoTests"}, flags...)
	if runner == "jest" {
		words = append([]string{"jest", "--passWithNoTests"}, append(flags, "--findRelatedTests")...)
	}
	return s.calling(root, append(words, quote(path))), true
}

// Only returns a suite that runs one test file, named as in Result.Files.
func (s Suite) Only(root, file string) (Suite, bool) {
	if info, err := os.Stat(filepath.Join(root, s.Dir, file)); err != nil || !info.Mode().IsRegular() {
		return Suite{}, false
	}
	if strings.HasSuffix(s.Command, "python -m pytest -q") || s.Command == "python3 -m pytest -q" {
		return Suite{Command: s.Command + " " + quote(file), Dir: s.Dir, Env: s.Env}, true
	}
	runner, flags, ok := s.jsRunner(root)
	if !ok {
		return Suite{}, false
	}
	words := append([]string{"vitest", "run"}, flags...)
	if runner == "jest" {
		words = append([]string{"jest"}, append(flags, "--runTestsByPath")...)
	}
	return s.calling(root, append(words, quote(file))), true
}

// Private returns the suite with test results in Go's cache that only one check
// sees. Go remembers a test by the files it opens itself. It cannot see what a
// program that the test starts reads, so an older result can be wrong. The time
// limit is part of the name of a result, and nanoseconds do not change it.
func (s Suite) Private(check time.Time) Suite {
	if strings.HasPrefix(s.Command, "go test ") && !strings.Contains(s.Command, "-timeout") {
		limit := 10*time.Minute + time.Duration(check.UnixNano()%int64(time.Second))
		s.Command = strings.Replace(s.Command, "go test ", "go test -timeout="+limit.String()+" ", 1)
	}
	return s
}

// Fresh returns the suite with Go's test cache off, for all packages or only
// the named ones.
func (s Suite) Fresh(packages ...string) Suite {
	if !strings.HasPrefix(s.Command, "go test") {
		return s
	}
	s.Command = strings.Replace(s.Command, "go test", "go test -count=1", 1)
	if len(packages) > 0 {
		s.Command = strings.Replace(s.Command, "./...", strings.Join(packages, " "), 1)
	}
	return s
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
	cmd.Env = append(cleanEnv(), "CI=1", "PYTHONDONTWRITEBYTECODE=1")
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
	if cmd.ProcessState != nil {
		result.Worked = cmd.ProcessState.UserTime() + cmd.ProcessState.SystemTime()
	}
	if ctx.Err() != nil {
		return result, ctx.Err()
	}
	text := output.String()
	if goEvents {
		// Other commands may follow it, and their tests are not in the events.
		result.IsEmpty = err == nil && !anyGoTest.MatchString(text) && !strings.ContainsAny(command, "&|;")
		text, result.Tests, result.Passed, result.Cached = readGoEvents(text)
	} else {
		text = ansi.ReplaceAllString(text, "")
		result.Tests, result.Files = failingTests(text), failingFiles(text)
		result.IsEmpty = noTestRan.MatchString(text) && !someTestRan.MatchString(text)
	}
	result.Tail = tail(text, 30)
	result.IsClash = clash.MatchString(text)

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
// user's repository instead of the sandbox, and the one the GitHub Action sets
// for Teeter itself.
func cleanEnv() []string {
	var env []string
	for _, pair := range os.Environ() {
		if !strings.HasPrefix(pair, "GIT_") && !strings.HasPrefix(pair, "TEETER_LINK_BASE=") {
			env = append(env, pair)
		}
	}
	return env
}

// readGoEvents turns "go test -json" output into the failing tests and the
// output that belongs to them. The rest is noise from tests that passed.
func readGoEvents(raw string) (text string, failed, passed, cached []string) {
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
			if event.Test == "" && strings.HasPrefix(event.Output, "ok ") && strings.Contains(event.Output, "\t(cached)") {
				cached = append(cached, event.Package)
			}
			if !strings.HasPrefix(event.Output, "=== ") {
				pending[from] += event.Output
			}
		case "pass":
			if event.Test == "" {
				passed = append(passed, event.Package)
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
	return output.String(), withoutParents(failed), passed, cached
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

var anyGoTest = regexp.MustCompile(`"Action":"run"`)

// noTestRan matches how runners say that they found nothing to run.
var noTestRan = regexp.MustCompile(`(?m)^(?:ℹ|#) tests 0$|^Ran 0 tests|^No test files found|^No tests found|^(?:=+ )?no tests ran|^0 examples, 0 failures`)

// someTestRan covers a command that tests several packages, some of them empty.
var someTestRan = regexp.MustCompile(`(?m)^(?:ℹ|#) tests [1-9]|\b[1-9]\d* (?:passed|failed|passing|failing|pass|fail)\b|^Ran [1-9]|^[1-9]\d* examples?,`)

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

// failedFile matches a test file with a failure, as Vitest, Jest and pytest
// print it.
var failedFile = regexp.MustCompile(`(?m)^\s*(?:FAIL\s+(?:\|[^|]+\|\s*)?([^\s>]+\.[cm]?[jt]sx?)\b|FAILED ([^\s:]+\.py)::)`)

func failingFiles(text string) []string {
	var files []string
	for _, match := range failedFile.FindAllStringSubmatch(text, -1) {
		if name := match[1] + match[2]; !slices.Contains(files, name) {
			files = append(files, name)
		}
	}
	return files
}

var clash = regexp.MustCompile(`(?i)EADDRINUSE|address already in use|database is locked`)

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
