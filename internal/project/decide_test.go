package project_test

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/glamboyosa/teeter/internal/check"
	"github.com/glamboyosa/teeter/internal/project"
	"github.com/glamboyosa/teeter/internal/store"
	"github.com/glamboyosa/teeter/internal/testrepo"
)

func looseKeys(report check.Report) []string {
	var keys []string
	for _, piece := range report.Pieces {
		if piece.Verdict == check.Loose {
			keys = append(keys, piece.Key)
		}
	}
	return keys
}

func decide(t *testing.T, found *project.Project, key string, choice store.Choice) {
	t.Helper()
	if err := found.Decide(key, choice, ""); err != nil {
		t.Fatalf("%q: %v", choice, err)
	}
}

// outKeys lists the pieces that can still be put back.
func outKeys(t *testing.T, found *project.Project) []string {
	t.Helper()
	decisions, err := found.Store.Decisions()
	if err != nil {
		t.Fatal(err)
	}
	var keys []string
	for key, decision := range decisions {
		if decision.Choice == store.Out {
			keys = append(keys, key)
		}
	}
	return keys
}

// The test holds every "held" line, which keeps the loose lines apart.
const holdsMarks = `[ "$(grep -c held cart.sh)" = "$(cat marks)" ] || { echo 'not ok 1 - marks'; exit 1; }` + "\n"

func separateLines(t *testing.T, count int) (testrepo.Repo, *project.Project, string) {
	t.Helper()
	repo, found := open(t)
	changed := strings.Replace(cart, "  echo free\n", strings.Repeat("  x=1\n  held=1\n", count)+"  echo free\n", 1)
	repo.Write(map[string]string{"cart.sh": changed, "marks": fmt.Sprint(count), "tests/run.sh": holdsMarks})
	return repo, found, changed
}

func TestUndoInAnyOrderRestoresTheExactFile(t *testing.T) {
	repo, found, changed := separateLines(t, 4)
	keys := looseKeys(run(t, found))
	if len(keys) < 3 {
		t.Fatalf("%d loose pieces", len(keys))
	}
	for _, key := range keys {
		decide(t, found, key, store.Out)
	}
	if got := repo.Read("cart.sh"); strings.Contains(got, "x=1") {
		t.Errorf("still there:\n%s", got)
	}
	slices.Sort(keys)
	for _, key := range keys {
		decide(t, found, key, "")
	}
	if got := repo.Read("cart.sh"); got != changed {
		t.Errorf("after undo:\n%s", got)
	}
}

func TestQuickTakeOutsAreAllKept(t *testing.T) {
	repo, found, _ := separateLines(t, 4)
	keys := looseKeys(run(t, found))
	var group sync.WaitGroup
	for _, key := range keys {
		group.Go(func() {
			if err := found.Decide(key, store.Out, ""); err != nil {
				t.Error(err)
			}
		})
	}
	group.Wait()
	if got := repo.Read("cart.sh"); strings.Contains(got, "x=1") || len(outKeys(t, found)) != len(keys) {
		t.Errorf("%d of %d choices saved, and the file is:\n%s", len(outKeys(t, found)), len(keys), got)
	}
}

func TestUndoStillWorksAfterANewCheck(t *testing.T) {
	repo, found := open(t)
	changed := strings.NewReplacer("free", "5", "echo end", "echo bye").Replace(cart)
	repo.Write(map[string]string{"cart.sh": changed, "tests/run.sh": `. ./cart.sh; [ "$(end)" = bye ] || { echo 'not ok 1 - end'; exit 1; }` + "\n"})
	decide(t, found, looseKeys(run(t, found))[0], store.Out)
	if next := run(t, found); len(looseKeys(next)) != 0 {
		t.Fatalf("still loose: %+v", next.Pieces)
	}
	keys := outKeys(t, found)
	if len(keys) != 1 {
		t.Fatalf("%d pieces can be put back", len(keys))
	}
	decide(t, found, keys[0], "")
	if got := repo.Read("cart.sh"); got != changed {
		t.Errorf("after undo:\n%s", got)
	}
}

func TestCodeThatCameBackNeedsANewChoice(t *testing.T) {
	repo, found := open(t)
	changed := strings.Replace(cart, "free", "5", 1)
	repo.Write(map[string]string{"cart.sh": changed})
	key := run(t, found).Pieces[0].Key
	decide(t, found, key, store.Out)
	repo.Write(map[string]string{"cart.sh": changed})
	run(t, found)
	if keys := outKeys(t, found); len(keys) != 0 {
		t.Fatalf("still called out: %v", keys)
	}
	decide(t, found, key, store.Out)
	if got := repo.Read("cart.sh"); got != cart {
		t.Errorf("not taken out again:\n%s", got)
	}
}

func TestUndoDoesNotRepeatALineTypedByHand(t *testing.T) {
	repo, found := open(t)
	changed := strings.Replace(cart, "ship() {\n", "ship() {\n  weigh=1\n", 1)
	repo.Write(map[string]string{"cart.sh": changed})
	key := run(t, found).Pieces[0].Key
	decide(t, found, key, store.Out)
	edited := strings.Replace(changed, "echo end", "echo later", 1)
	repo.Write(map[string]string{"cart.sh": edited})
	decide(t, found, key, "")
	if got := repo.Read("cart.sh"); got != edited {
		t.Errorf("after undo:\n%s", got)
	}
}

func TestUndoRestoresAnExecutableFile(t *testing.T) {
	repo, found := open(t)
	repo.Write(map[string]string{"gift.sh": "gift=1\n"})
	path := filepath.Join(repo.Dir, "gift.sh")
	if err := os.Chmod(path, 0o755); err != nil {
		t.Fatal(err)
	}
	key := run(t, found).Pieces[0].Key
	decide(t, found, key, store.Out)
	decide(t, found, key, "")
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() != 0o755 {
		t.Errorf("mode %v, err %v", info.Mode(), err)
	}
}

func TestKeepsTheFileWhenTheChoiceCannotBeSaved(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root can write anywhere")
	}
	repo, found := open(t)
	repo.Write(map[string]string{"gift.sh": "gift=1\n"})
	key := run(t, found).Pieces[0].Key
	if err := os.Chmod(found.Store.Dir, 0o500); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(found.Store.Dir, 0o700)
	if err := found.Decide(key, store.Out, ""); err == nil {
		t.Error("no error")
	}
	if got := repo.Read("gift.sh"); got != "gift=1\n" {
		t.Errorf("file is now %q", got)
	}
}

func TestUndoRefusesWhenTheLineMayAlreadyBeThere(t *testing.T) {
	repo, found := open(t)
	changed := strings.Replace(cart, "ship() {\n", "ship() {\n  weigh=1\n", 1)
	repo.Write(map[string]string{"cart.sh": changed})
	key := run(t, found).Pieces[0].Key
	decide(t, found, key, store.Out)
	edited := strings.Replace(changed, "echo free", "echo 55", 1)
	repo.Write(map[string]string{"cart.sh": edited})
	if err := found.Decide(key, "", ""); err == nil {
		t.Error("no error")
	}
	if got := repo.Read("cart.sh"); got != edited || len(outKeys(t, found)) != 1 {
		t.Errorf("file is now:\n%s", got)
	}
	decide(t, found, key, store.Done)
	if got := repo.Read("cart.sh"); got != edited || len(outKeys(t, found)) != 0 {
		t.Errorf("after the person said it is back:\n%s", got)
	}
}

func TestATwinDoesNotCountAsPutBack(t *testing.T) {
	const twin = "log() {\n  echo a\n  echo b\n  echo c\n}\n\n"
	repo, found := open(t)
	repo.Write(map[string]string{"cart.sh": twin + twin})
	repo.Commit("twins")
	repo.Write(map[string]string{
		"cart.sh":      strings.ReplaceAll(twin+twin, "  echo b\n", "  echo b\n  audit=1\n") + "held=1\n",
		"tests/run.sh": "grep -q held cart.sh || { echo 'not ok 1 - held'; exit 1; }\n",
	})
	keys := looseKeys(run(t, found))
	decide(t, found, keys[0], store.Out)
	edited := strings.Replace(repo.Read("cart.sh"), "echo c", "echo changed", 1)
	repo.Write(map[string]string{"cart.sh": edited})
	if err := found.Decide(keys[0], "", ""); err == nil && strings.Count(repo.Read("cart.sh"), "audit") != 2 {
		t.Errorf("said it was put back:\n%s", repo.Read("cart.sh"))
	}

	repo.Write(map[string]string{"cart.sh": strings.Replace(repo.Read("cart.sh"), "echo b\n  audit=1\n  echo c\n", "echo b\n  audit=1\n  echo d\n", 1)})
	before := repo.Read("cart.sh")
	if err := found.Decide(keys[1], store.Out, ""); err == nil && strings.Count(repo.Read("cart.sh"), "audit") == strings.Count(before, "audit") {
		t.Errorf("said it was taken out:\n%s", repo.Read("cart.sh"))
	}
}

func TestAChoiceDoesNotMoveToATwin(t *testing.T) {
	const twin = "log() {\n  echo a\n  echo b\n  echo c\n}\n\n"
	repo, found := open(t)
	repo.Write(map[string]string{"cart.sh": strings.Repeat(twin, 4)})
	repo.Commit("twins")
	repo.Write(map[string]string{
		"cart.sh":      strings.ReplaceAll(strings.Repeat(twin, 4), "  echo b\n", "  echo b\n  audit=1\n") + "held=1\n",
		"tests/run.sh": "grep -q held cart.sh || { echo 'not ok 1 - held'; exit 1; }\n",
	})
	keys := looseKeys(run(t, found))
	decide(t, found, keys[1], store.Fine)
	decide(t, found, keys[0], store.Out)
	if left := looseKeys(run(t, found)); len(left) != 3 || slices.Contains(left, keys[1]) {
		t.Errorf("%d loose, and one took over the choice", len(left))
	}
}

func TestNeverEditsAnotherBlockThatLooksTheSame(t *testing.T) {
	block := func(name, extra, next string) string {
		return name + "() {\n  echo a\n  echo b\n  echo c\n" + extra + "  echo " + next + "\n  echo e\n  echo f\n}\n\n"
	}
	const audit = "  audit=1\n"
	for name, second := range map[string]string{"put back": "", "take out": audit} {
		t.Run(name, func(t *testing.T) {
			repo, found := open(t)
			repo.Write(map[string]string{"cart.sh": block("one", "", "d") + block("two", "", "d")})
			repo.Commit("blocks")
			repo.Write(map[string]string{
				"cart.sh":      block("one", audit, "d") + block("two", second, "d") + "held=1\n",
				"tests/run.sh": "grep -q held cart.sh || { echo 'not ok 1 - held'; exit 1; }\n",
			})
			key := looseKeys(run(t, found))[0]
			if name == "put back" {
				decide(t, found, key, store.Out)
				edited := block("one", "", "new") + block("two", "", "d") + "held=1\n"
				repo.Write(map[string]string{"cart.sh": edited})
				if err := found.Decide(key, "", ""); err == nil || repo.Read("cart.sh") != edited {
					t.Errorf("err %v, file:\n%s", err, repo.Read("cart.sh"))
				}
				return
			}
			edited := block("one", audit, "new") + block("two", audit, "d") + "held=1\n"
			repo.Write(map[string]string{"cart.sh": edited})
			if err := found.Decide(key, store.Out, ""); err == nil || repo.Read("cart.sh") != edited {
				t.Errorf("err %v, file:\n%s", err, repo.Read("cart.sh"))
			}
		})
	}
}
