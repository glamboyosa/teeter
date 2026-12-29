package sandbox_test

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/glamboyosa/teeter/internal/sandbox"
)

func put(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func get(t *testing.T, path string) string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

// A linked workspace package has to lead to the copy. If it led back to the
// original, no test would ever notice a pulled piece.
func TestWorkspacePackagesPointIntoTheSandbox(t *testing.T) {
	root, box := t.TempDir(), t.TempDir()
	put(t, filepath.Join(root, "packages/ui/index.js"), "original")
	put(t, filepath.Join(root, "node_modules/left-pad/index.js"), "installed")
	if err := os.MkdirAll(filepath.Join(root, "node_modules/@shop"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../../packages/ui", filepath.Join(root, "node_modules/@shop/ui")); err != nil {
		t.Fatal(err)
	}
	put(t, filepath.Join(box, "packages/ui/index.js"), "copy")

	if _, err := (sandbox.Box{Dir: box}).LinkDependencies(root); err != nil {
		t.Fatal(err)
	}

	if got := get(t, filepath.Join(box, "node_modules/@shop/ui/index.js")); got != "copy" {
		t.Errorf("workspace package reads %q", got)
	}
	if got := get(t, filepath.Join(box, "node_modules/left-pad/index.js")); got != "installed" {
		t.Errorf("installed package reads %q", got)
	}
}

func TestFollowsALinkedNodeModules(t *testing.T) {
	shared, root, box := t.TempDir(), t.TempDir(), t.TempDir()
	put(t, filepath.Join(shared, "left-pad/index.js"), "installed")
	if err := os.Symlink(shared, filepath.Join(root, "node_modules")); err != nil {
		t.Fatal(err)
	}
	put(t, filepath.Join(root, "venv/bin/python"), "python")
	if _, err := (sandbox.Box{Dir: box}).LinkDependencies(root); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"node_modules/left-pad/index.js", "venv/bin/python"} {
		get(t, filepath.Join(box, name))
	}
}

func TestTestsCannotWriteTheirCacheIntoTheProject(t *testing.T) {
	root, box := t.TempDir(), t.TempDir()
	put(t, filepath.Join(root, "node_modules/.vite/results.json"), "original")
	if _, err := (sandbox.Box{Dir: box}).LinkDependencies(root); err != nil {
		t.Fatal(err)
	}
	put(t, filepath.Join(box, "node_modules/.vite/results.json"), "from a pull")
	if got := get(t, filepath.Join(root, "node_modules/.vite/results.json")); got != "original" {
		t.Errorf("the project's cache is now %q", got)
	}
}

func TestSkipsAFolderItMayNotRead(t *testing.T) {
	root := t.TempDir()
	locked := filepath.Join(root, "data")
	if err := os.Mkdir(locked, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := (sandbox.Box{Dir: t.TempDir()}).LinkDependencies(root); err != nil {
		t.Error(err)
	}
}

func TestEditablePythonPackagesLoadFromTheSandbox(t *testing.T) {
	root, box := t.TempDir(), t.TempDir()
	packages := filepath.Join(root, "api/.venv/lib/python3.13/site-packages")
	put(t, filepath.Join(packages, "_shop.pth"), filepath.Join(root, "src")+"\n/usr/lib/elsewhere\nimport something\n")
	put(t, filepath.Join(packages, "__editable___cart_finder.py"), "MAPPING = {'cart': '"+filepath.Join(root, "lib/cart")+"'}\n")
	put(t, filepath.Join(box, "api/app.py"), "")
	environments, err := (sandbox.Box{Dir: box}).LinkDependencies(root)
	if err != nil {
		t.Fatal(err)
	}
	got, err := sandbox.Box{Dir: box}.PythonPath(root, environments)
	if want := []string{filepath.Join(box, "src"), filepath.Join(box, "lib")}; err != nil || !slices.Equal(got, want) {
		t.Errorf("got %q, want %q, err %v", got, want, err)
	}
}

func TestCopyStaysInTheSandbox(t *testing.T) {
	root, box, real := t.TempDir(), t.TempDir(), t.TempDir()
	put(t, filepath.Join(root, "data/.env"), "secret")
	put(t, filepath.Join(root, "node_modules/x/.env"), "secret")
	put(t, filepath.Join(root, "app/.env"), "wanted")
	for _, name := range []string{"data", "node_modules"} {
		if err := os.Symlink(real, filepath.Join(box, name)); err != nil {
			t.Fatal(err)
		}
	}
	if err := (sandbox.Box{Dir: box}).Copy(root, []string{"data/.env", "node_modules/x/.env", "app/.env"}); err != nil {
		t.Fatal(err)
	}
	if got := get(t, filepath.Join(box, "app/.env")); got != "wanted" {
		t.Errorf("got %q", got)
	}
	if left, err := os.ReadDir(real); err != nil || len(left) != 0 {
		t.Errorf("it wrote %v into the real folder, %v", left, err)
	}
}
