package check

import (
	"slices"
	"testing"
)

func TestUsesThePythonThatBelongsToTheTests(t *testing.T) {
	both := []string{"/repo/api/.venv", "/repo/worker/.venv"}
	cases := map[string]struct {
		environments []string
		active       string
		testDir      string
		want         []string
	}{
		"its own service":  {both, "/repo/api/.venv", "/repo/worker/tests", []string{"/repo/worker/.venv"}},
		"nearest wins":     {[]string{"/repo/.venv", "/repo/api/.venv"}, "", "/repo/api", []string{"/repo/api/.venv"}},
		"the active one":   {both, "/envs/shop", "/repo", []string{"/envs/shop"}},
		"nothing to go by": {both, "", "/repo", both},
	}
	for name, test := range cases {
		t.Run(name, func(t *testing.T) {
			t.Setenv("VIRTUAL_ENV", test.active)
			if got := usedPythons(test.environments, test.testDir); !slices.Equal(got, test.want) {
				t.Errorf("got %q, want %q", got, test.want)
			}
		})
	}
}
