// Package testrepo builds small git repositories for tests.
package testrepo

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// Repo is a throwaway repository.
type Repo struct {
	t   *testing.T
	Dir string
}

// New starts a repository with these files committed on main.
func New(t *testing.T, files map[string]string) Repo {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	repo := Repo{t: t, Dir: dir}
	repo.Git("init", "-q", "-b", "main")
	repo.Write(files)
	repo.Commit("start")
	return repo
}

// Write creates or replaces files.
func (r Repo) Write(files map[string]string) {
	r.t.Helper()
	for name, text := range files {
		path := filepath.Join(r.Dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			r.t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			r.t.Fatal(err)
		}
	}
}

// Read returns a file's text.
func (r Repo) Read(name string) string {
	r.t.Helper()
	raw, err := os.ReadFile(filepath.Join(r.Dir, name))
	if err != nil {
		r.t.Fatal(err)
	}
	return string(raw)
}

// Commit saves everything.
func (r Repo) Commit(message string) {
	r.t.Helper()
	r.Git("add", "-A")
	r.Git("commit", "-q", "--allow-empty", "-m", message)
}

// Git runs git and returns what it printed.
func (r Repo) Git(args ...string) string {
	r.t.Helper()
	// Newer versions of git tidy up in the background after a commit. Their lock
	// file comes and goes while a test looks at the folder.
	settings := []string{"-c", "user.name=Test", "-c", "user.email=test@example.com", "-c", "commit.gpgsign=false", "-c", "maintenance.auto=false"}
	cmd := exec.Command("git", append(settings, args...)...)
	cmd.Dir = r.Dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		r.t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return string(out)
}
