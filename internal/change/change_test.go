package change_test

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/glamboyosa/teeter/internal/change"
	"github.com/glamboyosa/teeter/internal/testrepo"
)

func read(t *testing.T, dir string, spec change.Spec) *change.Change {
	t.Helper()
	found, err := change.Read(dir, spec, filepath.Join(t.TempDir(), "objects"))
	if err != nil {
		t.Fatal(err)
	}
	return found
}

func paths(c *change.Change) []string {
	var names []string
	for _, file := range c.Files {
		names = append(names, file.Status+" "+file.Path)
	}
	return names
}

func TestReadsUncommittedAndUntrackedWork(t *testing.T) {
	repo := testrepo.New(t, map[string]string{"a.go": "one\ntwo\nthree\n", "gone.go": "x\n", ".gitignore": "secret.go\n"})
	repo.Write(map[string]string{"a.go": "one\n2\nthree\n", "new name.go": "new\n", "q\"é.go": "new\n", "secret.go": "no\n"})
	if err := os.Remove(filepath.Join(repo.Dir, "gone.go")); err != nil {
		t.Fatal(err)
	}

	c := read(t, repo.Dir, change.Spec{})

	if want := []string{"modified a.go", "deleted gone.go", "added new name.go", "added q\"é.go"}; !slices.Equal(paths(c), want) {
		t.Fatalf("files = %q, want %q", paths(c), want)
	}
	hunk := c.Files[0].Hunks[0]
	if hunk.NewStart != 2 || !slices.Equal(hunk.Removed, []string{"two"}) || !slices.Equal(hunk.Added, []string{"2"}) {
		t.Errorf("hunk = %+v", hunk)
	}
}

func TestLeavesTheRepositoryAlone(t *testing.T) {
	repo := testrepo.New(t, map[string]string{"a.go": "one\n"})
	repo.Write(map[string]string{"a.go": "two\n", "b.go": "new\n"})
	snapshot := func() string {
		var all strings.Builder
		err := filepath.WalkDir(repo.Dir, func(path string, entry os.DirEntry, err error) error {
			if err != nil || entry.IsDir() {
				return err
			}
			raw, err := os.ReadFile(path)
			all.WriteString(path + "\x00" + string(raw))
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
		return all.String()
	}

	before := snapshot()
	c := read(t, repo.Dir, change.Spec{})
	if err := c.Checkout(filepath.Join(t.TempDir(), "box")); err != nil {
		t.Fatal(err)
	}
	if snapshot() != before {
		t.Error("reading the change wrote to the repository")
	}
}

func TestPicksTheChangeAPersonMeans(t *testing.T) {
	t.Run("a branch is compared with where it left main", func(t *testing.T) {
		repo := testrepo.New(t, map[string]string{"a.go": "one\n"})
		repo.Git("checkout", "-q", "-b", "feature")
		repo.Write(map[string]string{"b.go": "committed\n"})
		repo.Commit("add b")
		repo.Write(map[string]string{"c.go": "uncommitted\n"})
		c := read(t, repo.Dir, change.Spec{})
		if c.Label != "feature" || !slices.Equal(paths(c), []string{"added b.go", "added c.go"}) {
			t.Errorf("label %q, files %q", c.Label, paths(c))
		}
	})
	t.Run("a clean main means the last commit", func(t *testing.T) {
		repo := testrepo.New(t, map[string]string{"a.go": "one\n"})
		repo.Write(map[string]string{"b.go": "two\n"})
		repo.Commit("add b")
		c := read(t, repo.Dir, change.Spec{})
		if !strings.HasSuffix(c.Label, " add b") || !slices.Equal(paths(c), []string{"added b.go"}) {
			t.Errorf("label %q, files %q", c.Label, paths(c))
		}
	})
	t.Run("the first commit is all new", func(t *testing.T) {
		c := read(t, testrepo.New(t, map[string]string{"a.go": "one\n"}).Dir, change.Spec{})
		if !slices.Equal(paths(c), []string{"added a.go"}) {
			t.Errorf("files %q", paths(c))
		}
	})
	t.Run("a range is taken as given", func(t *testing.T) {
		repo := testrepo.New(t, map[string]string{"a.go": "one\n"})
		repo.Write(map[string]string{"b.go": "two\n"})
		repo.Commit("add b")
		repo.Write(map[string]string{"c.go": "three\n"})
		repo.Commit("add c")
		repo.Write(map[string]string{"d.go": "uncommitted\n"})
		c := read(t, repo.Dir, change.Spec{Range: "HEAD~2..HEAD"})
		if !slices.Equal(paths(c), []string{"added b.go", "added c.go"}) {
			t.Errorf("files %q", paths(c))
		}
	})
	t.Run("a subfolder only sees its own files", func(t *testing.T) {
		repo := testrepo.New(t, map[string]string{"web/a.ts": "one\n", "api/a.go": "one\n"})
		repo.Write(map[string]string{"web/a.ts": "two\n", "api/a.go": "two\n"})
		c := read(t, filepath.Join(repo.Dir, "web"), change.Spec{})
		if !slices.Equal(paths(c), []string{"modified web/a.ts"}) {
			t.Errorf("files %q", paths(c))
		}
	})
	t.Run("an unknown commit is named in the error", func(t *testing.T) {
		repo := testrepo.New(t, map[string]string{"a.go": "one\n"})
		_, err := change.Read(repo.Dir, change.Spec{Range: "nope"}, filepath.Join(t.TempDir(), "objects"))
		if err == nil || !strings.Contains(err.Error(), "nope") {
			t.Errorf("err = %v", err)
		}
	})
}

func TestUnpushedCommitsOnMainArePartOfTheChange(t *testing.T) {
	repo := testrepo.New(t, map[string]string{"a.go": "one\n"})
	repo.Git("update-ref", "refs/remotes/origin/main", "HEAD")
	repo.Write(map[string]string{"b.go": "two\n"})
	repo.Commit("not pushed")
	repo.Write(map[string]string{"c.go": "three\n"})
	if got := paths(read(t, repo.Dir, change.Spec{})); !slices.Equal(got, []string{"added b.go", "added c.go"}) {
		t.Errorf("files = %q", got)
	}
}
