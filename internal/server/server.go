// Package server is the local web app. It only listens on this machine unless
// told otherwise, and every request needs the key printed at start.
package server

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/glamboyosa/teeter/internal/check"
	"github.com/glamboyosa/teeter/internal/project"
	"github.com/glamboyosa/teeter/internal/store"
	"github.com/glamboyosa/teeter/internal/suite"
)

// Server is the web app for one project.
type Server struct {
	project  *project.Project
	settings project.Settings
	pages    fs.FS
	key      string
	base     context.Context

	checks sync.WaitGroup

	mu       sync.Mutex
	tickets  map[string]bool
	starting bool // a check started here has not ended
	failed   string
}

// New prepares a server. pages holds the built web app.
func New(ctx context.Context, found *project.Project, settings project.Settings, pages fs.FS) (*Server, error) {
	secret := make([]byte, 16)
	if _, err := rand.Read(secret); err != nil {
		return nil, err
	}
	return &Server{project: found, settings: settings, pages: pages, key: hex.EncodeToString(secret), base: ctx, tickets: map[string]bool{}}, nil
}

// Key is the secret that unlocks the app.
func (s *Server) Key() string { return s.key }

// Ticket returns a key that works once. Opening a browser puts the address in
// the process list, where other people on this machine can read it.
func (s *Server) Ticket() string {
	ticket := rand.Text()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.tickets[ticket] = true
	return ticket
}

func (s *Server) redeem(ticket string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	isGood := s.tickets[ticket]
	delete(s.tickets, ticket)
	return isGood
}

// Listen serves on listener until the context ends and its checks have
// removed their temporary copies.
func (s *Server) Listen(listener net.Listener) error {
	server := &http.Server{Handler: s.Handler(), ReadHeaderTimeout: 5 * time.Second, BaseContext: func(net.Listener) context.Context { return s.base }}
	go func() {
		<-s.base.Done()
		server.Close()
	}()
	err := server.Serve(listener)
	if !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	s.checks.Wait()
	return nil
}

// Handler routes requests.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/state", s.sendState)
	mux.HandleFunc("GET /api/events", s.sendEvents)
	mux.HandleFunc("POST /api/decide", s.decide)
	mux.HandleFunc("POST /api/check", s.check)
	mux.HandleFunc("POST /api/stop", s.stop)
	mux.Handle("GET /", http.FileServerFS(s.pages))
	return s.guard(mux)
}

// guard lets in only requests that carry the key. The app can edit files in
// the project, so another website open in the same browser must not reach it.
func (s *Server) guard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Security-Policy", "default-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; frame-ancestors 'none'")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("X-Content-Type-Options", "nosniff")

		// Cookies ignore the port, so the name keeps two projects apart.
		name := "teeter-" + s.key[:8]
		if given := r.URL.Query().Get("key"); given != "" && r.Method == http.MethodGet {
			if s.matches(given) || s.redeem(given) {
				http.SetCookie(w, &http.Cookie{Name: name, Value: s.key, Path: "/", HttpOnly: true, SameSite: http.SameSiteStrictMode})
				http.Redirect(w, r, "/", http.StatusSeeOther)
				return
			}
		}
		cookie, err := r.Cookie(name)
		if err != nil || !s.matches(cookie.Value) {
			http.Error(w, "Open the address that `teeter open` printed. It carries the key for this page.", http.StatusForbidden)
			return
		}
		if r.Method == http.MethodPost {
			origin, err := url.Parse(r.Header.Get("Origin"))
			if err != nil || origin.Host != r.Host {
				http.Error(w, "wrong origin", http.StatusForbidden)
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) matches(given string) bool {
	return subtle.ConstantTimeCompare([]byte(given), []byte(s.key)) == 1
}

// choice is a decision without the file text kept for undo.
type choice struct {
	Choice store.Choice `json:"choice"`
	Note   string       `json:"note"`
	Piece  check.Piece  `json:"piece"`
}

type state struct {
	Repo     string            `json:"repo"`
	Report   *check.Report     `json:"report"`
	Choices  map[string]choice `json:"choices"`
	Requests []project.Request `json:"requests"`
	Failed   string            `json:"failed"` // why the last check could not start
	CanStop  bool              `json:"canStop"`
}

func (s *Server) state() (state, error) {
	report, err := s.project.Store.Report()
	if err != nil {
		return state{}, err
	}
	decisions, err := s.project.Store.Decisions()
	if err != nil {
		return state{}, err
	}
	choices := map[string]choice{}
	for key, decision := range decisions {
		choices[key] = choice{decision.Choice, decision.Note, decision.Piece}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return state{
		Repo:     s.project.Root[strings.LastIndex(s.project.Root, "/")+1:],
		Report:   report,
		Choices:  choices,
		Requests: project.Requests(report, decisions),
		Failed:   s.failed,
		CanStop:  s.project.IsChecking(),
	}, nil
}

func (s *Server) sendState(w http.ResponseWriter, _ *http.Request) {
	current, err := s.state()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	json.NewEncoder(w).Encode(current)
}

// sendEvents pushes the state whenever it changes on disk, so a check started
// in a terminal or by an agent shows up here too.
func (s *Server) sendEvents(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-store")
	flusher := http.NewResponseController(w)
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()
	last := "nothing sent yet"
	for {
		s.mu.Lock()
		failed := s.failed
		s.mu.Unlock()
		if stamp := fmt.Sprint(s.project.Store.Stamp(), failed, s.project.IsChecking()); stamp != last {
			last = stamp
			current, err := s.state()
			if err != nil {
				return
			}
			raw, err := json.Marshal(current)
			if err != nil {
				return
			}
			fmt.Fprintf(w, "data: %s\n\n", raw)
			if flusher.Flush() != nil {
				return
			}
		}
		select {
		case <-r.Context().Done():
			return
		case <-ticker.C:
		}
	}
}

func (s *Server) decide(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Key    string       `json:"key"`
		Choice store.Choice `json:"choice"`
		Note   string       `json:"note"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&body); err != nil {
		http.Error(w, "unreadable request", http.StatusBadRequest)
		return
	}
	if err := s.project.Decide(body.Key, body.Choice, body.Note); err != nil {
		http.Error(w, err.Error(), http.StatusConflict)
		return
	}
	s.sendState(w, r)
}

func (s *Server) check(w http.ResponseWriter, _ *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.starting || s.base.Err() != nil {
		w.WriteHeader(http.StatusAccepted)
		return
	}
	s.starting, s.failed = true, ""
	settings := s.settings
	// Repeat the last check, so "check again" means the same change and command.
	if report, err := s.project.Store.Report(); err == nil && report != nil {
		if settings.Range == "" {
			settings.Range = report.Range
		}
		settings.Dir = report.Dir
		if report.IsGiven {
			settings.Suite = &suite.Suite{Command: report.Command, Dir: report.TestDir}
		}
	}
	s.checks.Go(func() {
		report, err := s.project.Check(s.base, settings, nil)
		s.mu.Lock()
		defer s.mu.Unlock()
		s.starting = false
		if err != nil && report.ID == "" {
			s.failed = err.Error() // it never got far enough to save a report
		}
	})
	w.WriteHeader(http.StatusAccepted)
}

func (s *Server) stop(w http.ResponseWriter, _ *http.Request) {
	s.project.Stop()
	w.WriteHeader(http.StatusAccepted)
}
