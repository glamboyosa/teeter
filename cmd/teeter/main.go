// Command teeter finds the parts of a code change that no test holds up.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strings"
	"syscall"
	"time"

	"github.com/glamboyosa/teeter/internal/change"
	"github.com/glamboyosa/teeter/internal/check"
	"github.com/glamboyosa/teeter/internal/mcpserver"
	"github.com/glamboyosa/teeter/internal/plain"
	"github.com/glamboyosa/teeter/internal/project"
	"github.com/glamboyosa/teeter/internal/server"
	"github.com/glamboyosa/teeter/web"
)

const usage = `Teeter pulls each piece out of a code change and runs your tests.
If they still pass, nothing is holding that piece up.

  teeter                  check this branch and your uncommitted changes
  teeter main...HEAD      check a range
  teeter abc123           check one commit
  teeter open             see the result in the browser
  teeter connect claude   let an agent use Teeter (claude, codex or opencode)
  teeter disconnect claude
  teeter watch claude     check this project each time the agent finishes (or codex)
  teeter unwatch claude
  teeter forget           delete what Teeter saved about this project
                          (--force, if pieces are still taken out)

Flags for a check:
  --test "make test"      test command, when the usual one is wrong
  --budget 5m             time to spend pulling pieces (default 3m)
  --workers 1             copies to test side by side (default: as many as help)
  --strict                exit with 1 if any piece is loose, or 2 if some have no answer
  --json                  print the report as JSON
  --markdown              print the report for a pull request comment
  --open                  open the browser while it runs

Flags for open:
  --port 4477             port to use
  --host 0.0.0.0          let other devices reach it
  --no-browser            only print the address
`

// errLoose makes --strict fail without printing an error.
var errLoose = errors.New("loose pieces")

func main() {
	signals := []os.Signal{os.Interrupt, syscall.SIGTERM}
	if !signal.Ignored(syscall.SIGHUP) { // nohup asks for that
		signals = append(signals, syscall.SIGHUP)
	}
	ctx, stop := signal.NotifyContext(context.Background(), signals...)
	defer stop()
	err := run(ctx, os.Args[1:])
	switch {
	case err == nil, errors.Is(err, flag.ErrHelp):
	case errors.Is(err, errLoose):
		os.Exit(1)
	default:
		fmt.Fprintln(os.Stderr, "teeter: "+err.Error())
		os.Exit(2)
	}
}

func run(ctx context.Context, args []string) error {
	command := ""
	if len(args) > 0 {
		command = args[0]
	}
	switch command {
	case "help", "-h", "--help":
		fmt.Print(usage)
		return nil
	case "version", "--version":
		fmt.Println("teeter " + version())
		return nil
	case "open":
		return open(ctx, args[1:])
	case "mcp":
		return mcpserver.Serve(ctx, ".", version(), project.Settings{Budget: defaultBudget, Repeats: true})
	case "connect", "disconnect":
		return connect(command, args[1:])
	case "watch", "unwatch":
		return watch(command, args[1:], os.Stdout)
	case "hook":
		return hook(ctx, os.Stdin, os.Stdout)
	case "forget":
		return forget(args[1:])
	}
	return checkChange(ctx, args)
}

func version() string {
	if info, ok := debug.ReadBuildInfo(); ok && info.Main.Version != "" {
		return info.Main.Version
	}
	return "dev"
}

const defaultBudget = 3 * time.Minute

// addCheckFlags registers the flags that shape a check.
func addCheckFlags(flags *flag.FlagSet, settings *project.Settings) {
	flags.StringVar(&settings.Command, "test", "", "")
	flags.DurationVar(&settings.Budget, "budget", defaultBudget, "")
	flags.IntVar(&settings.Workers, "workers", 0, "")
	flags.Usage = func() { fmt.Fprint(os.Stderr, usage) }
}

// parse reads flags on either side of the range, as in  teeter HEAD --json.
func parse(flags *flag.FlagSet, args []string) (string, error) {
	var words []string
	for {
		if err := flags.Parse(args); err != nil {
			return "", err
		}
		if flags.NArg() == 0 {
			break
		}
		words = append(words, flags.Arg(0))
		args = flags.Args()[1:]
	}
	if len(words) > 1 {
		return "", fmt.Errorf("expected one range, got %q", words)
	}
	return strings.Join(words, ""), nil
}

func checkChange(ctx context.Context, args []string) error {
	var settings project.Settings
	flags := flag.NewFlagSet("teeter", flag.ContinueOnError)
	addCheckFlags(flags, &settings)
	asJSON := flags.Bool("json", false, "")
	asMarkdown := flags.Bool("markdown", false, "")
	strict := flags.Bool("strict", false, "")
	inBrowser := flags.Bool("open", false, "")
	var err error
	if settings.Range, err = parse(flags, args); err != nil {
		return err
	}
	found, err := project.Open(".")
	if err != nil {
		return err
	}

	// Only a --test on this line changes it, and --test "" forgets it.
	flags.Visit(func(given *flag.Flag) {
		if given.Name == "test" {
			err = found.Store.KeepCommand(found.Dir, settings.Command)
		}
	})
	if err != nil {
		return err
	}

	var app *address
	if *inBrowser {
		if app, err = serve(ctx, found, settings, "127.0.0.1", 0); err != nil {
			return err
		}
		browse(app.once())
	}

	screen := newScreen(os.Stderr)
	report, err := found.Check(ctx, settings, screen.progress)
	screen.clear()
	if errors.Is(err, check.ErrTestsFail) {
		fmt.Fprintf(os.Stderr, "%s\n\n", indent(plain.Text(report.Output)))
		err = fmt.Errorf("%w. Command: %s\nTests run in a copy without ignored files. If they need one, such as .env, list it in .worktreeinclude", err, plain.Line(report.Command))
	}
	if errors.Is(err, change.ErrNoChange) && settings.Range != "" && !*asJSON {
		err = nil // a range can leave this folder alone
	}
	if *asMarkdown && errors.Is(err, check.ErrTestsFail) {
		fmt.Printf("%s\n**Teeter:** the tests fail, so nothing was checked.\n", markFor(found.Root, found.Dir))
	}
	if *asMarkdown && errors.Is(err, check.ErrNoneRan) {
		fmt.Printf("%s\n**Teeter:** %s.\n", markFor(found.Root, found.Dir), check.ErrNoneRan)
	}
	if *asMarkdown && errors.Is(err, check.ErrLeftBehind) {
		fmt.Printf("%s\n**Teeter:** %s.\n", markFor(found.Root, found.Dir), check.ErrLeftBehind)
	}
	if err != nil {
		if app == nil || ctx.Err() != nil {
			return err
		}
		fmt.Fprintln(os.Stderr, "teeter: "+err.Error())
	} else if *asJSON {
		encoder := json.NewEncoder(os.Stdout)
		encoder.SetIndent("", "  ")
		if err := encoder.Encode(report); err != nil {
			return err
		}
	} else if *asMarkdown {
		printMarkdown(os.Stdout, markFor(found.Root, found.Dir), report)
	} else {
		printReport(newStyle(os.Stdout), os.Stdout, report)
	}
	if app != nil {
		fmt.Fprintf(os.Stderr, "\nOpen at %s\nPress Ctrl+C to stop.\n", app.URL)
		if stopped := <-app.stopped; stopped != nil || err != nil {
			return errors.Join(err, stopped)
		}
	}
	if !*strict {
		return nil
	}
	return verdict(report)
}

// verdict is what --strict makes of a report.
func verdict(report check.Report) error {
	if report.Count(check.Loose) > 0 {
		return errLoose
	}
	if untried := report.Count(check.Untried); untried > 0 {
		return fmt.Errorf("time ran out before %d pieces were checked. Run it again to continue", untried)
	}
	for _, skipped := range report.Skipped {
		if strings.HasPrefix(skipped.Why, check.WhyFailing) || skipped.Why == check.WhyNoneRan {
			return fmt.Errorf("%s was not checked: %s", skipped.File, skipped.Why)
		}
	}
	if unclear := report.Count(check.Unclear); unclear > 0 {
		return fmt.Errorf("%d pieces are unclear, because a test is unreliable", unclear)
	}
	return nil
}

type address struct {
	URL     string
	once    func() string // the same page, with a key that works once
	stopped chan error
}

func serve(ctx context.Context, found *project.Project, settings project.Settings, host string, port int) (*address, error) {
	pages, err := web.Pages()
	if err != nil {
		return nil, err
	}
	app, err := server.New(ctx, found, settings, pages)
	if err != nil {
		return nil, err
	}
	listener, err := net.Listen("tcp", net.JoinHostPort(host, fmt.Sprint(port)))
	if err != nil {
		return nil, err
	}
	shown := host
	if host == "0.0.0.0" || host == "::" {
		if shown, err = os.Hostname(); err != nil {
			return nil, err
		}
	}
	page := fmt.Sprintf("http://%s/?key=", net.JoinHostPort(shown, fmt.Sprint(listener.Addr().(*net.TCPAddr).Port)))
	result := &address{
		URL:     page + app.Key(),
		once:    func() string { return page + app.Ticket() },
		stopped: make(chan error, 1),
	}
	go func() { result.stopped <- app.Listen(listener) }()
	return result, nil
}

func open(ctx context.Context, args []string) error {
	var settings project.Settings
	flags := flag.NewFlagSet("teeter open", flag.ContinueOnError)
	addCheckFlags(flags, &settings)
	port := flags.Int("port", 4477, "")
	host := flags.String("host", "127.0.0.1", "")
	noBrowser := flags.Bool("no-browser", false, "")
	var err error
	if settings.Range, err = parse(flags, args); err != nil {
		return err
	}
	found, err := project.Open(".")
	if err != nil {
		return err
	}
	app, err := serve(ctx, found, settings, *host, *port)
	if errors.Is(err, syscall.EADDRINUSE) {
		app, err = serve(ctx, found, settings, *host, 0)
	}
	if err != nil {
		return err
	}
	if !*noBrowser {
		browse(app.once())
	}
	fmt.Printf("%s\nPress Ctrl+C to stop.\n", app.URL)
	return <-app.stopped
}

// browse opens the default browser. A machine without one still has the
// printed address, so a failure here is not an error.
func browse(url string) {
	opener := "xdg-open"
	if runtime.GOOS == "darwin" {
		opener = "open"
	}
	if cmd := exec.Command(opener, url); cmd.Start() == nil {
		go cmd.Wait()
	}
}

// connect adds or removes the MCP server with the agent's own command, so the
// agent stays in charge of its settings file.
func connect(verb string, args []string) error {
	if len(args) != 1 {
		return fmt.Errorf("name one agent: teeter %s claude, codex or opencode", verb)
	}
	self, err := os.Executable()
	if err != nil {
		return err
	}
	if self, err = filepath.EvalSymlinks(self); err != nil {
		return err
	}
	agent := args[0]
	commands := map[string]map[string][]string{
		"claude": {
			"connect":    {"mcp", "add", "--scope", "user", "teeter", "--", self, "mcp"},
			"disconnect": {"mcp", "remove", "--scope", "user", "teeter"},
		},
		"codex": {
			"connect":    {"mcp", "add", "teeter", "--", self, "mcp"},
			"disconnect": {"mcp", "remove", "teeter"},
		},
		"opencode": {
			"connect": {"mcp", "add", "--global", "teeter", "--", self, "mcp"},
		},
	}
	verbs, known := commands[agent]
	if !known {
		return fmt.Errorf("unknown agent %q. For any other agent, add an MCP server that runs: %s mcp", agent, self)
	}
	words, supported := verbs[verb]
	if !supported {
		return fmt.Errorf("%s has no command to remove a server. Delete the \"teeter\" entry under \"mcp\" in its config file", agent)
	}
	fmt.Printf("Running: %s %s\n", agent, strings.Join(words, " "))
	cmd := exec.Command(agent, words...)
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("%s did not accept that: %w", agent, err)
	}
	return nil
}

func forget(args []string) error {
	flags := flag.NewFlagSet("teeter forget", flag.ContinueOnError)
	flags.Usage = func() { fmt.Fprint(os.Stderr, usage) }
	force := flags.Bool("force", false, "")
	if err := flags.Parse(args); err != nil {
		return err
	}
	found, err := project.Open(".")
	if err != nil {
		return err
	}
	out, err := found.TakenOut()
	if err != nil {
		return err
	}
	if out > 0 && !*force {
		return fmt.Errorf("%d pieces are taken out of your files, and this would delete the only copy. Undo them in  teeter open , or pass --force", out)
	}
	if err := os.RemoveAll(found.Store.Dir); err != nil {
		return err
	}
	fmt.Println("Deleted " + found.Store.Dir)
	return nil
}

func indent(text string) string { return "  " + strings.ReplaceAll(text, "\n", "\n  ") }

// isTerminal reports whether out is a screen rather than a file or a pipe.
func isTerminal(out io.Writer) bool {
	file, ok := out.(*os.File)
	if !ok {
		return false
	}
	info, err := file.Stat()
	return err == nil && info.Mode()&os.ModeCharDevice != 0 && os.Getenv("TERM") != "dumb"
}
