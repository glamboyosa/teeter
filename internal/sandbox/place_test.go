package sandbox_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/glamboyosa/teeter/internal/sandbox"
)

func place(t *testing.T, root string) (string, func()) {
	t.Helper()
	dir, release, err := sandbox.Place(root)
	if err != nil {
		t.Fatal(err)
	}
	return dir, release
}

func TestAProjectKeepsItsPlace(t *testing.T) {
	t.Setenv("TMPDIR", t.TempDir())
	first, release := place(t, "/shop")
	second, releaseSecond := place(t, "/shop")
	other, releaseOther := place(t, "/bank")
	if first == second || first == other {
		t.Errorf("two checks share %q: %q, %q", first, second, other)
	}
	release()
	releaseSecond()
	releaseOther()
	for _, dir := range []string{first, second, other} {
		if _, err := os.Stat(dir); err == nil {
			t.Errorf("%s was left behind", dir)
		}
	}
	again, release := place(t, "/shop")
	defer release()
	if again != first {
		t.Errorf("got %q, want %q again", again, first)
	}
}

func TestAPlaceStartsEmptyAndPrivate(t *testing.T) {
	t.Setenv("TMPDIR", t.TempDir())
	dir, release := place(t, "/shop")
	release()

	put(t, filepath.Join(dir, "box0/old.js"), "from a check that was killed")
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	// Its tests may still be running there.
	again, release := place(t, "/shop")
	release()
	if again == dir {
		t.Errorf("used %s right after a killed check", dir)
	}
	again, release = place(t, "/shop")
	if _, err := os.Stat(filepath.Join(again, "box0")); again != dir || err == nil {
		t.Errorf("%s is not an empty %s", again, dir)
	}
	release()

	// Someone else could open the door, or lead it elsewhere.
	elsewhere := t.TempDir()
	put(t, filepath.Join(elsewhere, "mine"), "keep")
	if err := os.Symlink(elsewhere, dir); err != nil {
		t.Fatal(err)
	}
	third, release := place(t, "/shop")
	release()
	if third == dir || get(t, filepath.Join(elsewhere, "mine")) != "keep" {
		t.Errorf("used the link at %s", dir)
	}
}
