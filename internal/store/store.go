// Package store keeps reports and choices outside the user's repository. The
// CLI, the web app and the MCP server share a project by reading these files.
package store

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"syscall"
	"time"

	"github.com/glamboyosa/teeter/internal/check"
	"github.com/glamboyosa/teeter/internal/suite"
)

// Choice is what a person decided about a loose piece.
type Choice string

const (
	WantTest Choice = "test" // asked an agent to cover it
	Fine     Choice = "fine" // does not need a test
	Out      Choice = "out"  // taken out of the working tree
	Done     Choice = "done" // was out, and the person put it back by hand
)

// Decision is a choice about one piece, kept between checks.
type Decision struct {
	Choice Choice      `json:"choice"`
	Note   string      `json:"note"`
	At     time.Time   `json:"at"`
	Piece  check.Piece `json:"piece"`
	// Report, File and Mode are set for a piece that is out. File is the text
	// that the piece's line numbers refer to, so undo can restore it exactly.
	Report string      `json:"report,omitempty"`
	File   string      `json:"file,omitempty"`
	Mode   fs.FileMode `json:"mode,omitempty"`
}

// Store is the saved state of one project.
type Store struct {
	Dir string
}

// Home is the folder that holds every project's state.
func Home() (string, error) {
	if home := os.Getenv("TEETER_HOME"); home != "" {
		return filepath.Abs(home)
	}
	if state := os.Getenv("XDG_STATE_HOME"); state != "" {
		return filepath.Join(state, "teeter"), nil
	}
	user, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(user, ".local", "state", "teeter"), nil
}

// Open returns the store for the repository at root.
func Open(root string) (*Store, error) {
	home, err := Home()
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256([]byte(root))
	dir := filepath.Join(home, filepath.Base(root)+"-"+hex.EncodeToString(sum[:4]))
	return &Store{Dir: dir}, os.MkdirAll(dir, 0o700)
}

// ErrBusy means another process is checking this project.
var ErrBusy = errors.New("another check of this project is running")

// Lock makes sure only one process checks the project at a time.
func (s *Store) Lock() (unlock func(), err error) {
	unlock, err = s.lock("lock", syscall.LOCK_NB)
	if errors.Is(err, syscall.EWOULDBLOCK) {
		return nil, ErrBusy
	}
	return unlock, err
}

// LockDecisions waits for its turn to change decisions and the files they
// edit. The web app and an agent's process can both do that.
func (s *Store) LockDecisions() (unlock func(), err error) { return s.lock("decisions.lock", 0) }

func (s *Store) lock(name string, how int) (unlock func(), err error) {
	file, err := os.OpenFile(filepath.Join(s.Dir, name), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(file.Fd()), syscall.LOCK_EX|how); err != nil {
		file.Close()
		return nil, err
	}
	return func() { file.Close() }, nil
}

// SaveReport replaces the saved report.
func (s *Store) SaveReport(report check.Report) error { return s.write("report.json", report) }

// Report returns the last report, or nil when the project was never checked.
func (s *Store) Report() (*check.Report, error) {
	var report check.Report
	if err := s.read("report.json", &report); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	if report.State == check.Running && syscall.Kill(report.PID, 0) != nil {
		report.State, report.Problem, report.Current = check.Stopped, "it did not finish", ""
	}
	return &report, nil
}

// Decisions returns every choice, by piece key.
func (s *Store) Decisions() (map[string]Decision, error) {
	decisions := map[string]Decision{}
	err := s.read("decisions.json", &decisions)
	if errors.Is(err, fs.ErrNotExist) {
		return decisions, nil
	}
	return decisions, err
}

// SaveDecisions replaces every choice. Hold LockDecisions around the change.
func (s *Store) SaveDecisions(decisions map[string]Decision) error {
	return s.write("decisions.json", decisions)
}

// KeepCommand remembers the test command a person gave for a folder. An empty
// one forgets it. Only call it for a person: agents get to run this command.
func (s *Store) KeepCommand(dir, command string) error {
	commands, err := s.commands()
	if err != nil || commands[realPath(dir)] == command {
		return err
	}
	commands[realPath(dir)] = command
	return s.write("commands.json", commands)
}

// Command returns the test command a person gave for a folder, or "".
func (s *Store) Command(dir string) (string, error) {
	commands, err := s.commands()
	return commands[realPath(dir)], err
}

func (s *Store) commands() (map[string]string, error) {
	commands := map[string]string{}
	err := s.read("commands.json", &commands)
	if errors.Is(err, fs.ErrNotExist) {
		return commands, nil
	}
	return commands, err
}

// realPath gives a folder one name, however a person or an agent got there.
func realPath(dir string) string {
	if real, err := filepath.EvalSymlinks(dir); err == nil {
		return real
	}
	return dir
}

// Told is what an agent has already heard from its Stop hook.
type Told struct {
	Version string        `json:"version"` // the code and folder of the last finished check
	Pieces  []check.Piece `json:"pieces"`
}

// Told returns what the agent has heard so far.
func (s *Store) Told() (Told, error) {
	told := Told{}
	err := s.read("told.json", &told)
	if errors.Is(err, fs.ErrNotExist) {
		err = nil
	}
	return told, err
}

// SaveTold replaces what the agent has heard.
func (s *Store) SaveTold(told Told) error { return s.write("told.json", told) }

// Stamp changes whenever the report or a decision is saved.
func (s *Store) Stamp() string {
	stamp := ""
	for _, name := range []string{"report.json", "decisions.json"} {
		if info, err := os.Stat(filepath.Join(s.Dir, name)); err == nil {
			stamp += info.ModTime().String()
		}
	}
	return stamp
}

func (s *Store) read(name string, into any) error {
	raw, err := os.ReadFile(filepath.Join(s.Dir, name))
	if err != nil {
		return err
	}
	return json.Unmarshal(raw, into)
}

// write replaces a file in one step, so a reader never sees half of it.
func (s *Store) write(name string, value any) error {
	raw, err := json.Marshal(value)
	if err != nil {
		return err
	}
	temp, err := os.CreateTemp(s.Dir, name+"-*")
	if err != nil {
		return err
	}
	defer os.Remove(temp.Name())
	if _, err := temp.Write(raw); err != nil {
		temp.Close()
		return err
	}
	if err := temp.Close(); err != nil {
		return err
	}
	return os.Rename(temp.Name(), filepath.Join(s.Dir, name))
}

// keptPulls is how many versions of the code keep their earlier results.
const keptPulls = 8

// Pulls remembers results, so a check that ran out of time carries on where
// it stopped. Every version of the code has its own file.
type Pulls struct {
	path string

	mu      sync.Mutex
	results map[string]suite.Result
}

// Pulls opens the remembered results and drops the oldest ones.
func (s *Store) Pulls() (*Pulls, error) {
	dir := filepath.Join(s.Dir, "pulls")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	age := func(entry fs.DirEntry) time.Time {
		if info, err := entry.Info(); err == nil {
			return info.ModTime()
		}
		return time.Time{}
	}
	sort.Slice(entries, func(a, b int) bool { return age(entries[a]).After(age(entries[b])) })
	for i, entry := range entries {
		if i >= keptPulls {
			if err := os.Remove(filepath.Join(dir, entry.Name())); err != nil {
				return nil, err
			}
		}
	}
	return &Pulls{path: dir}, nil
}

func (p *Pulls) file(tree string) string { return filepath.Join(p.path, tree+".json") }

// Load reads the results for one version of the code.
func (p *Pulls) Load(tree string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.results = map[string]suite.Result{}
	if raw, err := os.ReadFile(p.file(tree)); err == nil && json.Unmarshal(raw, &p.results) != nil {
		p.results = map[string]suite.Result{} // an unreadable cache only costs time
	}
}

// Get returns an earlier result.
func (p *Pulls) Get(key string) (suite.Result, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	result, ok := p.results[key]
	return result, ok
}

// Put remembers a result.
func (p *Pulls) Put(tree, key string, result suite.Result) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	result.Tail = ""
	p.results[key] = result
	raw, err := json.Marshal(p.results)
	if err != nil {
		return err
	}
	return os.WriteFile(p.file(tree), raw, 0o600)
}
