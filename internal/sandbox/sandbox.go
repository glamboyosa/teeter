// Package sandbox holds a throwaway copy of the user's project, where pieces
// of a change can be pulled out and put back.
package sandbox

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// dependencyDirs are ignored folders that a test run needs. They are linked
// from the real project instead of copied.
var dependencyDirs = map[string]bool{
	"node_modules": true,
	".venv":        true,
	"venv":         true,
	"vendor":       true,
	"deps":         true,
	".yarn":        true,
}

// caches are folders in node_modules that test runners write to.
var caches = map[string]bool{".cache": true, ".vite": true, ".vite-temp": true, ".vitest": true}

// Box is one sandbox directory.
type Box struct{ Dir string }

// LinkDependencies links the dependency folders of root into the sandbox, and
// returns the Python environments among them.
func (b Box) LinkDependencies(root string) (environments []string, err error) {
	err = filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if errors.Is(err, fs.ErrPermission) && entry != nil && entry.IsDir() {
			return filepath.SkipDir // such as the data folder of a database
		}
		if err != nil {
			return err
		}
		if entry.Name() == ".git" && entry.IsDir() {
			return filepath.SkipDir
		}
		if !dependencyDirs[entry.Name()] {
			return nil
		}
		// A second worktree often links node_modules from the first.
		if info, err := os.Stat(path); err != nil || !info.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		target := filepath.Join(b.Dir, rel)
		if _, err := os.Lstat(target); err == nil {
			return nil // tracked in git, so it is already here
		}
		if _, err := os.Stat(filepath.Dir(target)); err != nil {
			if entry.IsDir() {
				return filepath.SkipDir
			}
			return nil // belongs to a folder outside this change
		}
		if entry.Name() == "node_modules" {
			err = linkNodeModules(path, target)
		} else {
			err = os.Symlink(path, target)
		}
		if entry.Name() == ".venv" || entry.Name() == "venv" {
			environments = append(environments, path)
		}
		if err != nil || !entry.IsDir() {
			return err // SkipDir on a link would skip its neighbours
		}
		return filepath.SkipDir
	})
	return environments, err
}

// Copy brings files of root into the sandbox. It leaves out dependency folders,
// and anything behind a link, because that would write into the real folder.
func (b Box) Copy(root string, names []string) error {
	for _, name := range names {
		if slices.ContainsFunc(strings.Split(name, "/"), func(part string) bool { return dependencyDirs[part] }) {
			continue
		}
		source, target := filepath.Join(root, name), filepath.Join(b.Dir, name)
		info, err := os.Lstat(source)
		if err != nil {
			return err
		}
		if _, err := os.Lstat(target); err == nil || !info.Mode().IsRegular() {
			continue
		}
		raw, err := os.ReadFile(source)
		if err != nil {
			return err
		}
		if b.isBehindLink(name) {
			continue
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(target, raw, info.Mode().Perm()); err != nil {
			return err
		}
	}
	return nil
}

func (b Box) isBehindLink(name string) bool {
	for dir := filepath.Dir(name); dir != "."; dir = filepath.Dir(dir) {
		if info, err := os.Lstat(filepath.Join(b.Dir, dir)); err == nil && info.Mode()&fs.ModeSymlink != 0 {
			return true
		}
	}
	return false
}

// linkNodeModules builds a real folder of links. Workspace packages are
// relative links such as ../../packages/ui. Copying those links as they are
// makes them point into the sandbox. One link for the whole folder would make
// tests import the untouched originals, and every pulled piece would look loose.
func linkNodeModules(from, to string) error {
	if err := os.Mkdir(to, 0o755); err != nil {
		return err
	}
	entries, err := os.ReadDir(from)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		source, target := filepath.Join(from, entry.Name()), filepath.Join(to, entry.Name())
		if caches[entry.Name()] {
			if err := os.Mkdir(target, 0o755); err != nil {
				return err
			}
			continue
		}
		if strings.HasPrefix(entry.Name(), "@") && entry.IsDir() {
			if err := linkNodeModules(source, target); err != nil {
				return err
			}
			continue
		}
		link := source
		if entry.Type()&fs.ModeSymlink != 0 {
			original, err := os.Readlink(source)
			if err != nil {
				return err
			}
			if !filepath.IsAbs(original) {
				link = original
			}
		}
		if err := os.Symlink(link, target); err != nil {
			return err
		}
	}
	return nil
}

// Write replaces a file. A nil text removes it. The old file goes first, so
// that a link in the copy can never lead the new text into the real project.
func (b Box) Write(path string, text *string, mode fs.FileMode) error {
	target := filepath.Join(b.Dir, path)
	if err := os.Remove(target); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if text == nil {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(target, []byte(*text), mode); err != nil {
		return err
	}
	return os.Chmod(target, mode)
}

var quotedPath = regexp.MustCompile(`["'](/[^"']+)["']`)

// PythonPath lists the folders of root that Python environments install in
// editable mode, moved into the sandbox. Without it, tests would import the
// original code and every piece would look loose.
func (b Box) PythonPath(root string, environments []string) ([]string, error) {
	var found []string
	add := func(path string) {
		if rel, err := filepath.Rel(root, path); err == nil && filepath.IsLocal(rel) {
			found = append(found, filepath.Join(b.Dir, rel))
		}
	}
	for _, environment := range environments {
		packages := filepath.Join(environment, "lib", "python*", "site-packages")
		links, err := filepath.Glob(filepath.Join(packages, "*.pth"))
		if err != nil {
			return nil, err
		}
		for _, link := range links {
			raw, err := os.ReadFile(link)
			if err != nil {
				return nil, err
			}
			for _, line := range strings.Split(string(raw), "\n") {
				if line = strings.TrimSpace(line); filepath.IsAbs(line) {
					add(line)
				}
			}
		}
		// setuptools can use an import hook that names each package folder.
		hooks, err := filepath.Glob(filepath.Join(packages, "__editable__*.py"))
		if err != nil {
			return nil, err
		}
		for _, hook := range hooks {
			raw, err := os.ReadFile(hook)
			if err != nil {
				return nil, err
			}
			for _, match := range quotedPath.FindAllStringSubmatch(string(raw), -1) {
				add(filepath.Dir(match[1]))
			}
		}
	}
	return found, nil
}
