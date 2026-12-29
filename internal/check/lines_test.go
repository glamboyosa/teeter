package check

import (
	"slices"
	"strings"
	"testing"
)

func TestStatements(t *testing.T) {
	cases := map[string]struct {
		code string
		want []string
	}{
		"two statements":        {"a := 1\nb := 2", []string{"a := 1", "b := 2"}},
		"a block keeps its end": {"if a {\n\tb()\n}\nc()", []string{"if a {\n\tb()\n}", "c()"}},
		"else stays with if":    {"if a {\n\tb()\n} else {\n\tc()\n}\nd()", []string{"if a {\n\tb()\n} else {\n\tc()\n}", "d()"}},
		"python except stays":   {"try:\n    a()\nexcept E:\n    b()\nc()", []string{"try:\n    a()\nexcept E:\n    b()", "c()"}},
		"one function opens up": {"func f() {\n\ta()\n\tb()\n}", []string{"\ta()", "\tb()"}},
		"a chain stays whole":   {"x\n  .map(a)\n  .filter(b)\ny()", []string{"x\n  .map(a)\n  .filter(b)", "y()"}},
		"one line has no parts": {"a()", nil},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			lines := strings.Split(c.code, "\n")
			var got []string
			for _, s := range statements(lines) {
				got = append(got, strings.Join(lines[s.start:s.end], "\n"))
			}
			if !slices.Equal(got, c.want) {
				t.Errorf("got %q, want %q", got, c.want)
			}
		})
	}
}

func TestTellsTestsFromCode(t *testing.T) {
	tests := []string{"cart_test.go", "src/cart.test.ts", "src/cart.spec.tsx", "tests/cart.py", "test_cart.py", "spec/cart_spec.rb", "src/__tests__/cart.js"}
	code := []string{"cart.go", "src/latest.ts", "contest/main.py", "src/testimonials.tsx"}
	for _, name := range tests {
		if !isTest(name) {
			t.Errorf("%s is a test", name)
		}
	}
	for _, name := range code {
		if isTest(name) || !isCode(name) {
			t.Errorf("%s is code", name)
		}
	}
}

func TestTypesAreErased(t *testing.T) {
	cases := map[string]struct {
		file, above, code string
		want              bool
	}{
		"a type":                   {"a.ts", "", "export type Cell =\n  | string\n  | null;", true},
		"a type and a value":       {"a.ts", "", "type Cell = string;\nconst size = 4;", false},
		"a field in an interface":  {"a.ts", "interface Cart {\n  id: string;", "  total: number;", true},
		"a field in a nested type": {"a.ts", "type Cart = {\n  owner: {", "    name: string;", true},
		"a field in an object":     {"a.ts", "const cart = {\n  id: 1,", "  total: 2,", false},
		"a type import":            {"a.tsx", "", "import type { Cart } from './cart'", true},
		"a Go type":                {"a.go", "", "type Cell struct{}", false},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			lines := strings.Split(c.code, "\n")
			var above []string
			if c.above != "" {
				above = strings.Split(c.above, "\n")
			}
			text := append(append([]string{}, above...), lines...)
			if got := isErased(c.file, text, len(above)+1, lines); got != c.want {
				t.Errorf("got %v", got)
			}
		})
	}
}

func TestCastsAreErased(t *testing.T) {
	cases := map[string]struct {
		removed, added string
		want           bool
	}{
		"only the cast changed":    {"const a = (await get()) as { b: Old | null };", "const a = (await get()) as { b: New | null };", true},
		"a cast was added":         {"send(body)", "send(body as Payload<string>[])", true},
		"code changed too":         {"const a = one() as Old;", "const a = two() as New;", false},
		"code after the cast":      {"(x as Old).go()", "(x as New).stop()", false},
		"only the wording in text": {`say("same as before")`, `say("same as after")`, false},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			if got := sameWithoutTypes("a.ts", []string{c.removed}, []string{c.added}); got != c.want {
				t.Errorf("got %v", got)
			}
		})
	}
}
