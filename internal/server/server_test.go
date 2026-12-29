package server_test

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/glamboyosa/teeter/internal/check"
	"github.com/glamboyosa/teeter/internal/project"
	"github.com/glamboyosa/teeter/internal/server"
	"github.com/glamboyosa/teeter/internal/testrepo"
)

type app struct {
	*httptest.Server
	repo   testrepo.Repo
	key    string
	client *http.Client
}

func start(t *testing.T) app {
	t.Helper()
	t.Setenv("TEETER_HOME", t.TempDir())
	repo := testrepo.New(t, map[string]string{"cart.sh": "ship() {\n  echo free\n}\n"})
	repo.Write(map[string]string{"cart.sh": "ship() {\n  echo 5\n}\n"})
	found, err := project.Open(repo.Dir)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	pages := fstest.MapFS{"index.html": {Data: []byte("<title>Teeter</title>")}}
	built, err := server.New(ctx, found, project.Settings{Command: "sh -n cart.sh", Budget: time.Minute, Workers: 1}, pages)
	if err != nil {
		t.Fatal(err)
	}
	web := httptest.NewServer(built.Handler())
	t.Cleanup(web.Close)
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	return app{Server: web, repo: repo, key: built.Key(), client: &http.Client{Jar: jar}}
}

func (a app) get(t *testing.T, path string) (int, string) {
	t.Helper()
	response, err := a.client.Get(a.URL + path)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	body, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatal(err)
	}
	return response.StatusCode, string(body)
}

func (a app) post(t *testing.T, path, origin, body string) (int, string) {
	t.Helper()
	request, err := http.NewRequest(http.MethodPost, a.URL+path, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Origin", origin)
	response, err := a.client.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	text, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatal(err)
	}
	return response.StatusCode, string(text)
}

func TestOnlyTheKeyOpensTheApp(t *testing.T) {
	app := start(t)
	for _, path := range []string{"/", "/api/state", "/api/events", "/?key=wrong"} {
		if status, _ := app.get(t, path); status != http.StatusForbidden {
			t.Errorf("%s without a key: %d", path, status)
		}
	}
	if status, _ := app.post(t, "/api/check?key="+app.key, app.URL, ""); status != http.StatusForbidden {
		t.Errorf("a key in the address must not allow a change: %d", status)
	}
	if status, body := app.get(t, "/?key="+app.key); status != http.StatusOK || !strings.Contains(body, "Teeter") {
		t.Errorf("with the key: %d %s", status, body)
	}
	if status, _ := app.get(t, "/api/state"); status != http.StatusOK {
		t.Errorf("after the key was given once: %d", status)
	}
}

func TestOtherWebsitesCannotChangeFiles(t *testing.T) {
	app := start(t)
	app.get(t, "/?key="+app.key)
	for _, origin := range []string{"", "null", "https://example.com", "http://127.0.0.1:1"} {
		if status, _ := app.post(t, "/api/decide", origin, `{}`); status != http.StatusForbidden {
			t.Errorf("origin %q: %d", origin, status)
		}
	}
}

type shown struct {
	Report  *check.Report
	Choices map[string]struct{ Choice string }
}

func TestCheckThenDecide(t *testing.T) {
	app := start(t)
	app.get(t, "/?key="+app.key)

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, app.URL+"/api/events", nil)
	if err != nil {
		t.Fatal(err)
	}
	stream, err := app.client.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Body.Close()
	events := bufio.NewScanner(stream.Body)
	events.Buffer(nil, 1<<20)
	next := func(wanted func(shown) bool) shown {
		t.Helper()
		for events.Scan() {
			raw, isData := strings.CutPrefix(events.Text(), "data: ")
			if !isData {
				continue
			}
			var got shown
			if err := json.Unmarshal([]byte(raw), &got); err != nil {
				t.Fatal(err)
			}
			if wanted(got) {
				return got
			}
		}
		t.Fatalf("the stream ended: %v", events.Err())
		return shown{}
	}

	// A project that was never checked still has to send something, or the
	// page stays blank.
	next(func(got shown) bool { return got.Report == nil })

	if status, body := app.post(t, "/api/check", app.URL, ""); status != http.StatusAccepted {
		t.Fatalf("check: %d %s", status, body)
	}
	done := next(func(got shown) bool { return got.Report != nil && got.Report.State == check.Done })
	if len(done.Report.Pieces) != 1 || done.Report.Pieces[0].Verdict != check.Loose {
		t.Fatalf("pieces = %+v", done.Report.Pieces)
	}

	key := done.Report.Pieces[0].Key
	if status, body := app.post(t, "/api/decide", app.URL, `{"key":"`+key+`","choice":"out"}`); status != http.StatusOK {
		t.Fatalf("decide: %d %s", status, body)
	}
	next(func(got shown) bool { return got.Choices[key].Choice == "out" })
	if got := app.repo.Read("cart.sh"); !strings.Contains(got, "echo free") {
		t.Errorf("the piece is still in the file:\n%s", got)
	}

	if status, _ := app.post(t, "/api/decide", app.URL, `{"key":"nope","choice":"fine"}`); status != http.StatusConflict {
		t.Errorf("unknown piece: %d", status)
	}
}

// A check from a subfolder runs that folder's tests, and so must the repeat.
func TestCheckAgainRepeatsTheSameTests(t *testing.T) {
	t.Setenv("TEETER_HOME", t.TempDir())
	repo := testrepo.New(t, map[string]string{
		"go.mod":            "module example.com/shop\n\ngo 1.21\n",
		"rate/rate.go":      "package rate\n\nfunc Rate() int { return 1 }\n",
		"rate/rate_test.go": "package rate\n",
		"use/use_test.go":   "package use\n\nimport (\n\t\"testing\"\n\n\t\"example.com/shop/rate\"\n)\n\nfunc TestRate(t *testing.T) {\n\tif rate.Rate() < 2 {\n\t\tt.Skip()\n\t}\n}\n",
	})
	repo.Write(map[string]string{
		"rate/rate.go":    "package rate\n\nfunc Rate() int { return 5 }\n",
		"use/use_test.go": strings.Replace(repo.Read("use/use_test.go"), "t.Skip()", "t.Fatal()", 1),
	})
	found, err := project.Open(repo.Dir + "/rate")
	if err != nil {
		t.Fatal(err)
	}
	first, err := found.Check(context.Background(), project.Settings{Budget: time.Minute, Workers: 1}, nil)
	if err != nil {
		t.Fatalf("%v\n%s", err, first.Output)
	}

	elsewhere, err := project.Open(repo.Dir)
	if err != nil {
		t.Fatal(err)
	}
	built, err := server.New(t.Context(), elsewhere, project.Settings{Budget: time.Minute, Workers: 1}, fstest.MapFS{})
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodPost, "/api/check", nil)
	request.Header.Set("Origin", "http://"+request.Host)
	request.AddCookie(&http.Cookie{Name: "teeter-" + built.Key()[:8], Value: built.Key()})
	built.Handler().ServeHTTP(httptest.NewRecorder(), request)

	for range 300 {
		again, err := found.Store.Report()
		if err != nil {
			t.Fatal(err)
		}
		if again.ID == first.ID || again.State == check.Running {
			time.Sleep(100 * time.Millisecond)
			continue
		}
		if len(again.Pieces) != 1 || again.Pieces[0].Verdict != first.Pieces[0].Verdict || again.TestDir != first.TestDir || again.Command != first.Command {
			t.Errorf("first %+v\nagain %+v", first.Pieces, again.Pieces)
		}
		return
	}
	t.Error("no second check")
}

func TestATicketWorksOnce(t *testing.T) {
	t.Setenv("TEETER_HOME", t.TempDir())
	found, err := project.Open(testrepo.New(t, nil).Dir)
	if err != nil {
		t.Fatal(err)
	}
	built, err := server.New(t.Context(), found, project.Settings{}, fstest.MapFS{})
	if err != nil {
		t.Fatal(err)
	}
	ticket := built.Ticket()
	for _, want := range []int{http.StatusSeeOther, http.StatusForbidden} {
		answer := httptest.NewRecorder()
		built.Handler().ServeHTTP(answer, httptest.NewRequest(http.MethodGet, "/?key="+ticket, nil))
		if answer.Code != want {
			t.Errorf("status %d, want %d", answer.Code, want)
		}
	}
}
