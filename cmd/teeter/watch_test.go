package main

import (
	"strings"
	"testing"
)

func TestWatchKeepsWhatIsThere(t *testing.T) {
	before := `{"model":"opus","hooks":{"Stop":[{"hooks":[{"type":"command","command":"say <done>"}]}],"PreToolUse":[]},"allow":["b","a"]}`
	after, err := withHook([]byte(before), true)
	if err != nil {
		t.Fatal(err)
	}
	last := -1
	for _, want := range []string{`"model": "opus"`, `"say <done>"`, `"teeter hook"`, `"PreToolUse": []`, `"allow"`, `"b"`, `"a"`} {
		at := strings.Index(string(after), want)
		if at <= last {
			t.Fatalf("%s is missing or moved in:\n%s", want, after)
		}
		last = at
	}
	if again, err := withHook(after, true); err != nil || again != nil {
		t.Errorf("it was added twice: %s %v", again, err)
	}
	gone, err := withHook(after, false)
	if err != nil || strings.Contains(string(gone), "teeter hook") || !strings.Contains(string(gone), "say <done>") {
		t.Errorf("took out too much or too little: %s %v", gone, err)
	}
	mixed := `{"hooks":{"Stop":[{"hooks":[{"command":"teeter hook"},{"command":"mine"}]}]}}`
	if gone, err := withHook([]byte(mixed), false); err != nil || !strings.Contains(string(gone), "mine") || strings.Contains(string(gone), "teeter") {
		t.Errorf("a hook beside it was lost: %s %v", gone, err)
	}
	for _, broken := range []string{"{", "[]", "// a comment\n{}", `{"hooks":[]}`} {
		if got, err := withHook([]byte(broken), true); err == nil {
			t.Errorf("%q became %s", broken, got)
		}
	}
}
