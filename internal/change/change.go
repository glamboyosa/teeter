// Package change reads a git change without writing to the user's repository.
package change

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Hunk is one contiguous edit. NewStart is 1-based. When Added is empty,
// NewStart is the line after which the removed lines used to sit.
type Hunk struct {
	OldStart, NewStart int
	Removed, Added     []string
}

// File is one changed file at its new path.
type File struct {
	Path    string
	Status  string // added, modified, deleted
	Skip    string // why this file cannot be judged, if it cannot
	Mode    os.FileMode
	NewText string
	Hunks   []Hunk
}

// Change is a diff between two trees, plus the private object store that holds them.
type Change struct {
	Root  string // repository top level
	Dir   string // directory the user ran in, relative to Root
	Label string
	Tree  string // tree object for the new side
	Files []File
	// IsLastCommit is true when nothing is in progress, so Read fell back to
	// the last commit.
	IsLastCommit bool

	env []string
}

// Spec says which change to read. The zero value means "work it out".
type Spec struct {
	Range string // "main...HEAD", "abc123..def456" or a single commit
	// IsTest recognises test files. When they are all that is new since the
	// last commit, they belong to that commit: someone is adding what it lacks.
	IsTest func(path string) bool
}

// ErrNoChange means the two sides are identical.
var ErrNoChange = errors.New("no change to check: the working tree is clean and there is no earlier commit to compare")

// Read resolves spec from dir. Objects it has to create go into objectDir.
func Read(dir string, spec Spec, objectDir string) (*Change, error) {
	top, err := run(dir, nil, "rev-parse", "--show-toplevel", "--show-prefix")
	if err != nil {
		return nil, fmt.Errorf("%s is not inside a git repository", dir)
	}
	lines := strings.SplitN(strings.TrimRight(top, "\n"), "\n", 2)
	c := &Change{Root: lines[0]}
	if len(lines) > 1 {
		c.Dir = strings.TrimSuffix(lines[1], "/")
	}

	objects, err := run(c.Root, nil, "rev-parse", "--path-format=absolute", "--git-path", "objects")
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(objectDir, 0o755); err != nil {
		return nil, err
	}
	c.env = []string{
		"GIT_OBJECT_DIRECTORY=" + objectDir,
		"GIT_ALTERNATE_OBJECT_DIRECTORIES=" + strings.TrimSpace(objects),
		"GIT_OPTIONAL_LOCKS=0",
	}

	base, err := c.resolve(spec, filepath.Join(objectDir, "index"))
	if err != nil {
		return nil, err
	}
	if err := c.readFiles(base); err != nil {
		return nil, err
	}
	if len(c.Files) == 0 {
		return nil, ErrNoChange
	}
	return c, nil
}

// resolve sets Tree and Label and returns the base to compare against.
func (c *Change) resolve(spec Spec, index string) (string, error) {
	if spec.Range != "" && spec.Range != "HEAD" {
		return c.resolveRange(spec.Range)
	}

	head, err := c.git("rev-parse", "--verify", "-q", "HEAD")
	if err != nil {
		return "", errors.New("this repository has no commits yet")
	}
	tree, err := c.snapshot(index)
	if err != nil {
		return "", err
	}
	headTree, err := c.git("rev-parse", "HEAD^{tree}")
	if err != nil {
		return "", err
	}
	branch, _ := c.git("rev-parse", "--abbrev-ref", "HEAD")

	if spec.Range == "" {
		if base := c.forkPoint(head); base != "" {
			c.Tree, c.Label = tree, branch
			return base, nil
		}
	}
	hasNewTests := false
	if tree != headTree {
		if hasNewTests, err = c.areAll(spec.IsTest, headTree, tree); err != nil {
			return "", err
		}
		if !hasNewTests && spec.Range == "" {
			c.Tree, c.Label = tree, "uncommitted changes"
			return head, nil
		}
	}
	c.IsLastCommit = true
	base, err := c.resolveRange("HEAD")
	if hasNewTests && err == nil {
		c.Tree = tree
		c.Label += ", with your new tests"
	}
	return base, err
}

// areAll reports whether every file that differs between two trees passes a
// check.
func (c *Change) areAll(check func(string) bool, from, to string) (bool, error) {
	if check == nil {
		return false, nil
	}
	out, err := c.git("diff", "--name-only", "--no-renames", "-z", from, to)
	if err != nil {
		return false, err
	}
	for _, path := range strings.Split(strings.TrimRight(out, "\x00"), "\x00") {
		if !check(path) {
			return false, nil
		}
	}
	return true, nil
}

// forkPoint returns where the current branch left the default branch, or ""
// when HEAD is already on it.
func (c *Change) forkPoint(head string) string {
	candidates := []string{"origin/main", "origin/master", "main", "master"}
	if remote, err := c.git("symbolic-ref", "-q", "--short", "refs/remotes/origin/HEAD"); err == nil {
		candidates = append([]string{remote}, candidates...)
	}
	for _, name := range candidates {
		base, err := c.git("merge-base", name, "HEAD")
		if err != nil {
			continue
		}
		if base == head {
			return ""
		}
		return base
	}
	return ""
}

func (c *Change) resolveRange(spec string) (string, error) {
	from, to, isRange := strings.Cut(spec, "..")
	if isRange {
		if to = strings.TrimPrefix(to, "."); to == "" {
			to = "HEAD"
		}
		if strings.Contains(spec, "...") {
			base, err := c.git("merge-base", from, to)
			if err != nil {
				return "", fmt.Errorf("cannot find where %s and %s meet", from, to)
			}
			from = base
		}
	} else {
		from, to = spec+"~1", spec
	}
	tree, err := c.git("rev-parse", "--verify", "-q", to+"^{tree}")
	if err != nil {
		return "", fmt.Errorf("unknown commit %q", to)
	}
	if _, err := c.git("rev-parse", "--verify", "-q", from+"^{commit}"); err != nil {
		if isRange {
			return "", fmt.Errorf("unknown commit %q", from)
		}
		// The first commit has no parent, so all of it is new.
		if from, err = c.git("hash-object", "-t", "tree", "-w", os.DevNull); err != nil {
			return "", err
		}
	}
	c.Tree = tree
	c.Label = spec
	if !isRange {
		if subject, err := c.git("log", "-1", "--format=%h %s", to); err == nil {
			c.Label = subject
		}
	}
	return from, nil
}

// snapshot writes the working tree, including untracked files, as a tree
// object. The index and objects both live outside the user's .git folder.
func (c *Change) snapshot(index string) (string, error) {
	env := append([]string{"GIT_INDEX_FILE=" + index}, c.env...)
	if _, err := run(c.Root, env, "read-tree", "HEAD"); err != nil {
		return "", err
	}
	if _, err := run(c.Root, env, "add", "-A", "--", "."); err != nil {
		return "", err
	}
	out, err := run(c.Root, env, "write-tree")
	return strings.TrimSpace(out), err
}

var hunkHeader = regexp.MustCompile(`^@@ -(\d+)(?:,(\d+))? \+(\d+)(?:,(\d+))? @@`)

func (c *Change) readFiles(base string) error {
	args := []string{"-c", "core.quotepath=off", "diff", "--no-color", "--no-ext-diff", "--no-textconv", "-U0", "-M",
		"--src-prefix=a/", "--dst-prefix=b/", base, c.Tree}
	if c.Dir != "" {
		args = append(args, "--", c.Dir)
	}
	out, err := run(c.Root, c.env, args...)
	if err != nil {
		return err
	}
	modes, err := c.modes()
	if err != nil {
		return err
	}
	for _, block := range splitBefore(out, "diff --git ") {
		file, err := parseFile(block)
		if err != nil {
			return err
		}
		switch modes[file.Path] {
		case "120000":
			file.Skip = "symbolic link"
		case "160000":
			file.Skip = "submodule"
		case "100755":
			file.Mode = 0o755
		default:
			file.Mode = 0o644
		}
		if file.Status == "deleted" {
			file.Skip = "deleted file"
		}
		if file.Skip == "" {
			if file.NewText, err = run(c.Root, c.env, "cat-file", "blob", c.Tree+":"+file.Path); err != nil {
				return err
			}
			// Pieces are saved as JSON, which cannot hold other encodings.
			if !utf8.ValidString(block) || !utf8.ValidString(file.NewText) {
				file.Skip = "not UTF-8 text"
			}
		}
		c.Files = append(c.Files, file)
	}
	return nil
}

// modes returns the git mode of every file on the new side.
func (c *Change) modes() (map[string]string, error) {
	out, err := run(c.Root, c.env, "ls-tree", "-r", "-z", c.Tree)
	if err != nil {
		return nil, err
	}
	modes := map[string]string{}
	for _, entry := range strings.Split(out, "\x00") {
		about, path, found := strings.Cut(entry, "\t")
		if found {
			modes[path] = about[:6]
		}
	}
	return modes, nil
}

func parseFile(block string) (File, error) {
	file := File{Status: "modified"}
	lines := strings.Split(strings.TrimSuffix(block, "\n"), "\n")
	var oldPath string
	i := 1
	for ; i < len(lines) && !strings.HasPrefix(lines[i], "@@ "); i++ {
		line := lines[i]
		switch {
		case strings.HasPrefix(line, "new file"):
			file.Status = "added"
		case strings.HasPrefix(line, "deleted file"):
			file.Status = "deleted"
		case strings.HasPrefix(line, "Binary files"):
			file.Skip = "binary file"
		case strings.HasPrefix(line, "--- ") && line != "--- /dev/null":
			oldPath = strings.TrimPrefix(unquote(line[4:]), "a/")
		case strings.HasPrefix(line, "+++ ") && line != "+++ /dev/null":
			file.Path = strings.TrimPrefix(unquote(line[4:]), "b/")
		case strings.HasPrefix(line, "rename to "):
			file.Path = unquote(line[10:])
		}
	}
	if file.Path == "" {
		file.Path = oldPath
	}
	if file.Path == "" {
		// Mode changes, empty files and binaries name the path only here.
		if at := strings.LastIndex(lines[0], ` "b/`); at >= 0 {
			file.Path = strings.TrimPrefix(unquote(lines[0][at+1:]), "b/")
		} else {
			header := strings.TrimPrefix(lines[0], "diff --git a/")
			_, file.Path, _ = strings.Cut(header, " b/")
		}
	}

	for ; i < len(lines); i++ {
		line := lines[i]
		if m := hunkHeader.FindStringSubmatch(line); m != nil {
			oldStart, err := strconv.Atoi(m[1])
			if err != nil {
				return file, err
			}
			newStart, err := strconv.Atoi(m[3])
			if err != nil {
				return file, err
			}
			file.Hunks = append(file.Hunks, Hunk{OldStart: oldStart, NewStart: newStart})
			continue
		}
		hunk := &file.Hunks[len(file.Hunks)-1]
		switch {
		case strings.HasPrefix(line, "-"):
			hunk.Removed = append(hunk.Removed, line[1:])
		case strings.HasPrefix(line, "+"):
			hunk.Added = append(hunk.Added, line[1:])
		}
	}
	return file, nil
}

// Checkout writes the new side of the change into dir.
func (c *Change) Checkout(dir string) error {
	index := filepath.Join(filepath.Dir(dir), filepath.Base(dir)+".index")
	defer os.Remove(index)
	env := append([]string{"GIT_INDEX_FILE=" + index}, c.env...)
	if _, err := run(c.Root, env, "read-tree", c.Tree); err != nil {
		return err
	}
	_, err := run(c.Root, env, "checkout-index", "-a", "-f", "--prefix="+dir+"/")
	return err
}

func (c *Change) git(args ...string) (string, error) {
	out, err := run(c.Root, c.env, args...)
	return strings.TrimSpace(out), err
}

// Git prepares a git command that ignores settings which would run a program
// of the repository's choice. A clone can bring such settings along in a bare
// repository that is committed as ordinary files.
func Git(args ...string) *exec.Cmd {
	return exec.Command("git", append([]string{"-c", "core.fsmonitor=false", "-c", "core.hooksPath=/dev/null", "-c", "safe.bareRepository=explicit"}, args...)...)
}

func run(dir string, env []string, args ...string) (string, error) {
	cmd := Git(args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), env...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("git %s: %w: %s", args[0], err, strings.TrimSpace(stderr.String()))
	}
	return stdout.String(), nil
}

func splitBefore(text, marker string) []string {
	var blocks []string
	for _, part := range strings.Split("\n"+text, "\n"+marker)[1:] {
		blocks = append(blocks, marker+part)
	}
	return blocks
}

func unquote(path string) string {
	path = strings.TrimSuffix(path, "\t")
	if strings.HasPrefix(path, `"`) {
		if plain, err := strconv.Unquote(path); err == nil {
			return plain
		}
	}
	return path
}

// Ignored returns the changed files that match a file of ignore patterns at the
// top of the project. Git reads the patterns, so they work as in .gitignore. It
// does so in an empty repository, where no other ignore file has a say.
func (c *Change) Ignored(name string) (map[string]bool, error) {
	ignored := map[string]bool{}
	patterns, err := os.ReadFile(filepath.Join(c.Root, name))
	if errors.Is(err, fs.ErrNotExist) {
		return ignored, nil
	}
	if err != nil {
		return nil, err
	}
	empty, err := os.MkdirTemp("", "teeter-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(empty)
	if _, err := run(empty, nil, "init", "-q"); err != nil {
		return nil, err
	}
	if err := os.WriteFile(filepath.Join(empty, ".gitignore"), patterns, 0o644); err != nil {
		return nil, err
	}
	var paths strings.Builder
	for _, file := range c.Files {
		paths.WriteString(file.Path + "\x00")
	}
	cmd := Git("-c", "core.excludesFile=/dev/null", "check-ignore", "--no-index", "-z", "--stdin")
	cmd.Dir = empty
	cmd.Stdin = strings.NewReader(paths.String())
	out, err := cmd.Output()
	var exit *exec.ExitError
	if err != nil && !(errors.As(err, &exit) && exit.ExitCode() == 1) { // 1 means that nothing matches
		return nil, fmt.Errorf("read %s: %w", name, err)
	}
	for _, path := range strings.Split(string(out), "\x00") {
		ignored[path] = true
	}
	return ignored, nil
}

// Included returns the ignored files that match a file of patterns at the top
// of the project.
func (c *Change) Included(name string) ([]string, error) {
	list := filepath.Join(c.Root, name)
	if _, err := os.Stat(list); errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	out, err := run(c.Root, c.env, "ls-files", "--others", "--ignored", "--exclude-from="+list, "-z")
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", name, err)
	}
	return strings.FieldsFunc(out, func(char rune) bool { return char == 0 }), nil
}
