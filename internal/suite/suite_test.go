package suite

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestNamesFailingTests(t *testing.T) {
	cases := map[string]struct{ output, want string }{
		"vitest":           {" FAIL  src/cart.test.ts > cart > adds tax 4ms\n", "src/cart.test.ts > cart > adds tax"},
		"vitest workspace": {" FAIL  |web| src/cart.test.ts > adds tax\n", "src/cart.test.ts > adds tax"},
		"jest":             {"  ● cart › adds tax\n", "cart › adds tax"},
		"jest, no group":   {"  ● adds tax\n", "adds tax"},
		"node:test":        {"✖ adds tax (1.2ms)\n", "adds tax"},
		"TAP":              {"not ok 3 - adds tax\n", "adds tax"},
		"bun":              {"(fail) cart > adds tax [0.40ms]\n", "cart > adds tax"},
		"pytest":           {"FAILED tests/test_cart.py::test_tax - assert 1 == 2\n", "tests/test_cart.py::test_tax"},
		"cargo":            {"test cart::adds_tax ... FAILED\n", "cart::adds_tax"},
		"rspec":            {"rspec ./spec/cart_spec.rb:4 # Cart adds tax\n", "Cart adds tax"},
		"ExUnit":           {"  1) test adds tax (CartTest)\n", "adds tax (CartTest)"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			if got := failingTests(c.output); !slices.Equal(got, []string{c.want}) {
				t.Errorf("got %q, want %q", got, c.want)
			}
		})
	}
}

func TestRunTellsOutcomesApart(t *testing.T) {
	run := func(t *testing.T, command string, limit time.Duration) Result {
		t.Helper()
		result, err := Suite{Command: command}.Run(context.Background(), t.TempDir(), limit)
		if err != nil {
			t.Fatal(err)
		}
		return result
	}
	cases := map[string]struct {
		command string
		want    Outcome
	}{
		"passes":                     {"true", Passed},
		"a test fails":               {"echo 'not ok 1 - tax'; exit 1", Failed},
		"fails without naming tests": {"exit 1", Failed},
		"does not compile":           {"echo 'src/a.ts(1,2): error TS2304: Cannot find name'; exit 2", Broken},
		"only a whole file fails":    {"echo '● cart.test.js'; echo 'SyntaxError: Unexpected token'; exit 1", Broken},
		// The code loaded, so a test did have its say.
		"a test sees a syntax error": {"echo 'not ok 1 - parses'; echo 'SyntaxError: bad input'; exit 1", Failed},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			if got := run(t, c.command, 5*time.Second).Outcome; got != c.want {
				t.Errorf("got %s, want %s", got, c.want)
			}
		})
	}
	t.Run("hangs, with a child process", func(t *testing.T) {
		start := time.Now()
		if got := run(t, "sleep 30 & sleep 30", 200*time.Millisecond).Outcome; got != TimedOut {
			t.Errorf("got %s, want %s", got, TimedOut)
		}
		if took := time.Since(start); took > 5*time.Second {
			t.Errorf("took %s to stop", took)
		}
	})
}

func TestGoOutputKeepsOnlyWhatFailed(t *testing.T) {
	dir := t.TempDir()
	files := map[string]string{
		"go.mod":    "module example.com/cart\n\ngo 1.24\n",
		"a_test.go": "package cart\n\nimport \"testing\"\n\nfunc TestGood(t *testing.T) { t.Log(\"all good\") }\n\nfunc TestBad(t *testing.T) {\n\tt.Run(\"tax\", func(t *testing.T) { t.Error(\"want 12\") })\n}\n",
	}
	for name, text := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	result, err := Suite{Command: Detect(dir, "")}.Run(context.Background(), dir, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(result.Tests, []string{"TestBad/tax"}) {
		t.Errorf("tests = %q", result.Tests)
	}
	if !strings.Contains(result.Tail, "want 12") || strings.Contains(result.Tail, "all good") {
		t.Errorf("tail = %s", result.Tail)
	}

	if err := os.WriteFile(filepath.Join(dir, "a.go"), []byte("package cart\n\nvar x = missing\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	result, err = Suite{Command: Detect(dir, "")}.Run(context.Background(), dir, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if result.Outcome != Broken || !strings.Contains(result.Tail, "undefined: missing") {
		t.Errorf("outcome %s, tail = %s", result.Outcome, result.Tail)
	}
}

func TestDetect(t *testing.T) {
	node := `{"scripts":{"test":"vitest run"}}`
	cases := []struct {
		files map[string]string
		want  string
	}{
		{map[string]string{"go.mod": ""}, "go test ./..."},
		{map[string]string{"package.json": node}, "npm test"},
		{map[string]string{"package.json": node, "pnpm-lock.yaml": ""}, "pnpm test"},
		{map[string]string{"package.json": node, "bun.lock": ""}, "bun run test"},
		{map[string]string{"package.json": "{}"}, ""},
		{map[string]string{"pyproject.toml": "[tool.pytest.ini_options]"}, "python3 -m pytest -q"},
		{map[string]string{"pyproject.toml": "", "test_cart.py": ""}, "python3 -m pytest -q"},
		{map[string]string{"pyproject.toml": "[tool.ruff]", "cart.test.js": ""}, ""},
		{map[string]string{"Cargo.toml": ""}, "cargo test"},
		{nil, ""},
	}
	for _, c := range cases {
		dir := t.TempDir()
		for name, text := range c.files {
			if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		if got := Detect(dir, ""); got != c.want {
			t.Errorf("%v: got %q, want %q", c.files, got, c.want)
		}
	}
}

func TestAServerLeftBehindDoesNotFailTheRun(t *testing.T) {
	result, err := Suite{Command: "sleep 30 & echo $! > pid"}.Run(context.Background(), t.TempDir(), time.Minute)
	if err != nil || result.Outcome != Passed {
		t.Errorf("outcome %v, err %v", result.Outcome, err)
	}
}

func TestRelatedOnlyTrustsAPlainScript(t *testing.T) {
	cases := map[string]struct{ command, script, want string }{
		"vitest":              {"pnpm test", "vitest run", "vitest related --run --passWithNoTests 'src/a b.ts'"},
		"vitest with flags":   {"npm test", "vitest --run --silent", "vitest related --run --passWithNoTests --silent 'src/a b.ts'"},
		"jest":                {"yarn test", "jest --ci", "jest --passWithNoTests --ci --findRelatedTests 'src/a b.ts'"},
		"a build first":       {"npm test", `jest","pretest":"tsc`, ""},
		"a filter":            {"npm test", "vitest run unit", ""},
		"a flag with a value": {"npm test", "jest --config other.js", ""},
		"two commands":        {"npm test", "tsc && vitest run", ""},
		"another runner":      {"npm test", "node --test", ""},
		"another command":     {"make test", "vitest run", ""},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			if err := os.MkdirAll(filepath.Join(root, "web"), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(root, "web", "package.json"), []byte(`{"scripts":{"test":"`+c.script+`"}}`), 0o644); err != nil {
				t.Fatal(err)
			}
			got, ok := Suite{Command: c.command, Dir: "web"}.Related(root, "web/src/a b.ts")
			if got.Command != c.want || ok != (c.want != "") {
				t.Errorf("got %q, want %q", got.Command, c.want)
			}
		})
	}
}

func TestNoticesThatNothingRan(t *testing.T) {
	for output, want := range map[string]bool{
		"ℹ tests 0\nℹ pass 0":                          true,
		"Ran 0 tests in 0.000s\n\nNO TESTS RAN":        true,
		"======= no tests ran in 0.01s =======":        true,
		"No test files found, exiting with code 1":     true,
		"ℹ tests 0\nℹ tests 4":                         false,
		"No tests found\nTests:  3 passed, 3 total":    false,
		"ok, it printed something about tests 0 today": false,
	} {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "out"), []byte(output+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		result, err := Suite{Command: "cat out"}.Run(context.Background(), dir, time.Minute)
		if err != nil || result.IsEmpty != want {
			t.Errorf("%q: got %v, %v", output, result.IsEmpty, err)
		}
	}
}

func TestTeetersOwnSettingsStayOutOfTheTests(t *testing.T) {
	t.Setenv("TEETER_LINK_BASE", "https://example.com")
	t.Setenv("GIT_DIR", "/elsewhere")
	t.Setenv("SHOP", "open")
	result, err := Suite{Command: `[ -z "$TEETER_LINK_BASE$GIT_DIR" ] && [ "$SHOP" = open ]`}.Run(context.Background(), t.TempDir(), time.Minute)
	if err != nil || result.Outcome != Passed {
		t.Errorf("got %v, %v", result, err)
	}
}

func TestNamesTheFilesThatFailed(t *testing.T) {
	for output, want := range map[string][]string{
		" FAIL  src/cart.test.ts > total > adds tax\n FAIL  src/cart.test.ts > ship": {"src/cart.test.ts"},
		" FAIL  |unit| src/cart.test.tsx > total":                                    {"src/cart.test.tsx"},
		"FAIL src/a.test.js (5.2 s)\nFAIL src/b.test.js":                             {"src/a.test.js", "src/b.test.js"},
		"FAILED tests/test_cart.py::test_total - assert 1 == 2":                      {"tests/test_cart.py"},
		"PASS src/a.test.js\nnot ok 1 - total":                                       nil,
	} {
		if got := failingFiles(output); !slices.Equal(got, want) {
			t.Errorf("%q: got %q, want %q", output, got, want)
		}
	}
}

func TestOnlyRunsOneFile(t *testing.T) {
	root := t.TempDir()
	for name, text := range map[string]string{"package.json": `{"scripts":{"test":"jest --ci"}}`, "it's.test.js": "", "test_a.py": ""} {
		if err := os.WriteFile(filepath.Join(root, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, c := range []struct{ command, file, want string }{
		{"npm test", "it's.test.js", `jest --ci --runTestsByPath 'it'\''s.test.js'`},
		{"npm test", "gone.test.js", ""},
		{"make test", "it's.test.js", ""},
		{"python3 -m pytest -q", "test_a.py", "python3 -m pytest -q 'test_a.py'"},
	} {
		if got, ok := (Suite{Command: c.command}).Only(root, c.file); got.Command != c.want || ok != (c.want != "") {
			t.Errorf("%s: got %q, want %q", c.command, got.Command, c.want)
		}
	}
}

func TestGoResultsBelongToOneCheck(t *testing.T) {
	suite, now := Suite{Command: "go test ./..."}, time.Unix(1, 5)
	if got := suite.Private(now).Command; got != "go test -timeout=10m0.000000005s ./..." {
		t.Errorf("got %q", got)
	}
	if got := suite.Fresh("shop/a", "shop/b").Command; got != "go test -count=1 shop/a shop/b" {
		t.Errorf("got %q", got)
	}
	for _, command := range []string{"go test -timeout 1m ./...", "npm test"} {
		if got := (Suite{Command: command}).Private(now).Command; got != command {
			t.Errorf("got %q", got)
		}
	}
}
