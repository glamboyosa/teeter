package mcpserver

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/glamboyosa/teeter/internal/change"
	"github.com/glamboyosa/teeter/internal/project"
)

// open finds a project inside the repository or folder the agent works in. A
// check runs the tests of a project, so an agent that was tricked must not be
// able to pick any folder on the machine.
func (s *server) open(dir string) (*project.Project, error) {
	base, err := realPath(s.dir)
	if err != nil {
		return nil, err
	}
	root, err := repository(base)
	if dir == "" {
		if err != nil {
			return nil, err
		}
		return project.Open(s.dir)
	}
	if err == nil {
		base = root
	}
	if dir, err = realPath(dir); err != nil {
		return nil, err
	}
	outside := fmt.Errorf("%s is outside %s, where this agent started. Ask the person to start the agent in that project, or to run teeter there", dir, base)
	if base == "/" || !isInside(base, dir) {
		return nil, outside
	}
	if root, err = repository(dir); err != nil {
		return nil, err
	}
	if !isInside(base, root) {
		return nil, outside
	}
	return project.Open(dir)
}

// repository returns the top folder of the repository around dir. The files in
// .git can claim that the code or its history is anywhere on the machine, so
// it believes them only when both sides agree.
func repository(dir string) (string, error) {
	cmd := change.Git("rev-parse", "--path-format=absolute", "--show-toplevel", "--git-dir", "--git-common-dir")
	cmd.Dir = dir
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("%s is not inside a git repository", dir)
	}
	misleading := fmt.Errorf("the Git settings of %s point at another folder, so an agent cannot check it. A person can run teeter there", dir)
	var paths []string
	for _, line := range strings.Split(strings.TrimSuffix(string(out), "\n"), "\n") {
		path, err := realPath(line)
		if err != nil {
			return "", misleading
		}
		paths = append(paths, path)
	}
	if len(paths) != 3 {
		return "", misleading
	}
	root, gitDir, common := paths[0], paths[1], paths[2]
	isShared := gitDir != common
	if !isInside(root, dir) || isShared && filepath.Dir(gitDir) != filepath.Join(common, "worktrees") {
		return "", misleading
	}
	for _, name := range []string{"objects", "refs"} {
		if path, err := realPath(filepath.Join(common, name)); err != nil || !isInside(common, path) {
			return "", misleading
		}
	}
	if gitDir == filepath.Join(root, ".git") || agree(root, gitDir) {
		return root, nil
	}
	return "", misleading
}

// agree reports whether a folder and a Git folder kept elsewhere name each
// other. Git writes down both for linked worktrees and for submodules.
func agree(root, gitDir string) bool {
	leads := func(from, path, to string) bool {
		if !filepath.IsAbs(path) {
			path = filepath.Join(from, path)
		}
		path, err := realPath(path)
		return err == nil && path == to
	}
	isRoot := func(path string) bool { return leads(gitDir, path, root) }

	raw, err := os.ReadFile(filepath.Join(root, ".git"))
	if err != nil || !leads(root, strings.TrimSpace(strings.TrimPrefix(string(raw), "gitdir:")), gitDir) {
		return false
	}
	if raw, err := os.ReadFile(filepath.Join(gitDir, "gitdir")); err == nil {
		file := strings.TrimSpace(string(raw))
		return filepath.Base(file) == ".git" && isRoot(filepath.Dir(file))
	}
	for _, name := range []string{"config", "config.worktree"} { // a sparse checkout moves it to the second
		out, err := change.Git("config", "--file", filepath.Join(gitDir, name), "core.worktree").Output()
		if err == nil {
			return isRoot(strings.TrimSuffix(string(out), "\n"))
		}
	}
	return false
}

func realPath(dir string) (string, error) {
	dir, err := filepath.Abs(dir)
	if err != nil {
		return "", err
	}
	return filepath.EvalSymlinks(dir)
}

func isInside(base, dir string) bool {
	relative, err := filepath.Rel(base, dir)
	return err == nil && filepath.IsLocal(relative)
}
