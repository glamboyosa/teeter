# Teeter

Teeter shows which parts of a code change no test protects. It deletes each piece, one at a time, and runs your tests. If they still pass, no test would notice that piece going missing.

Coverage says a test ran a line. Teeter says a test would fail without it. On [one Docket commit](https://github.com/glamboyosa/docket/commit/f7946cb) every test passes, yet 15 of 27 pieces can each be deleted without a failure. Go's coverage report marks 9 of those 15 as fully covered.

Eleven of the 15 change what the program does, and four are text on the screen. One is the check for an empty folder: without it, pressing the right arrow there crashes Docket, and every test still passes.

On well-tested code it can find nothing at all. That was so for four [Cobra](https://github.com/spf13/cobra) commits (`ad460ea`, `746ef07`, `6dec1ae`, `1995054`) and four [Commander.js](https://github.com/tj/commander.js) commits (`1536d5b`, `46c6f6b`, `130cf3a`, `a9f06dd`).

It is a Go command line tool with a local web app and an MCP server, so you and your coding agent see the same result.

![A change shown as a tower of blocks. Orange blocks are pieces no test holds.](docs/tower.png)

## Install

macOS and Linux:

```bash
curl -fsSL https://teeter.glamboyosa.xyz/install.sh | sh
```

This downloads the [latest release](https://github.com/glamboyosa/teeter/releases), checks its checksum, and puts one file in `~/.local/bin/teeter`. The web app is inside it. Run it again to update.

Releases after v0.3.0 are signed with a record of the commit and job that built them. To check a download: `gh attestation verify teeter_linux_amd64.tar.gz --repo glamboyosa/teeter`.

To have your agent do it, say: "Read https://teeter.glamboyosa.xyz/agents.md and set up Teeter in this project."

With Go 1.27 or newer:

```bash
go install github.com/glamboyosa/teeter/cmd/teeter@latest
```

## Use

[Watch a 23 second film](https://teeter.glamboyosa.xyz/teeter.mp4), or try it on [teeter.glamboyosa.xyz](https://teeter.glamboyosa.xyz).

Run it in any git repository that has tests:

```console
$ teeter
157ee37 Refresh TUI document total after import  ·  go test ./...

1 of 4 pieces are loose. No test fails without them.

internal/tui/model.go
  ▀ line 90
    +     m.refreshingAfterImport = false

2 held by a test  ·  1 will not build without them, so tests had no say
22 pulls in 11s

Decide what to do about them: teeter open
```

Teeter checks everything since your branch left the remote's `main`, plus uncommitted work. Without a remote it compares with the local `main`. If that finds nothing, it checks the last commit. You can also name a range: `teeter main...HEAD` or `teeter abc123`.

`teeter open` shows the change as a tower standing on your test command. Orange blocks are loose. For each one you can:

- **Ask for a test.** Your agent picks the request up over MCP, or you copy it as text.
- **Take it out.** This edits your file. It stays in a list under the tower, so you can put it back after later checks too.
- **Say it's fine.** The tower straightens as you decide.

<img src="docs/phone.png" alt="The same change on a phone, with one loose piece open" width="300">

When you have written a missing test, run the same command again. New test files count towards your last commit, so you don't have to commit them first.

### With an agent

```bash
teeter connect claude
```

This also works for `codex` and `opencode`. The agent gets three tools: `check_change`, `check_result` and `requested_tests`. A request counts as covered only when a new check sees a test fail without that piece. The agent cannot mark it done.

If Teeter picks the wrong test command, run `teeter --test "make test"` in that folder once. The agent's checks of that folder use yours from then on. `teeter --test ""` forgets it.

<details>
<summary>What a tricked agent can and cannot do</summary>

An agent can read something hostile and act on it. So:

- **Its Teeter tools take no command.** The command comes from the project, or from `teeter --test` in a terminal. An agent that may use your terminal can run that too, like any other command.
- **It can only check projects inside the repository or folder it started in.** Links and Git settings that move a project outside are refused. History that a repository borrows from another one is not checked.
- **It sees hidden characters as codes**, such as `\u{202e}`. Test output is marked as output on every line.
- **There is no port.** The agent starts Teeter and talks to it directly.

Teeter is not a sandbox. A check runs your project's tests with your user's access, as `npm test` does. An agent that can edit your files can change what those tests do, so allowing `check_change` without asking allows that code to run. Do not connect it to an agent that works on code you would not run yourself.

</details>

Start a new agent session after connecting. To hand over the tests you asked for, say: "Write the tests I asked for in Teeter."

### When your agent says it's done

`teeter hook` checks the change each time the agent wants to stop. If a piece is loose, the agent is sent back to add a test or explain why it does not need one. It hears about each piece once.

We gave Codex this hook and a small task. It finished with "All tests passed." Teeter sent it back, and it answered: "The existing suite covers neither negative quantities nor rounding."

Run this in a project:

```bash
teeter watch claude
```

Use `teeter watch codex` for Codex, then type `/hooks` in Codex and trust the new hook. `teeter unwatch claude` takes it out again.

It adds a Stop hook to `.claude/settings.json` or `.codex/hooks.json` in that project, and leaves your other settings as they are. A check stops after 100 seconds, and the next one goes on from there. If your tests are too slow for that, it says so once.

### On pull requests

This comments with the loose pieces, and updates the same comment on each push.

```yaml
name: Teeter

on: pull_request

permissions:
  contents: read
  pull-requests: write

jobs:
  teeter:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@v7
        with:
          fetch-depth: 0
      # Install what your tests need here.
      - uses: glamboyosa/teeter@v0.3.0
        with:
          test: npm test
```

Leave `test` out if Teeter finds your test command by itself. Set `strict: true` to fail the job when a piece is loose, and `workers: 1` if your tests share a database. On pull requests from forks, GitHub does not let it comment, so the report is in the job summary.

### With local CI

If you run CI on your own machine, add Teeter as a step. With [gh signoff](https://github.com/basecamp/gh-signoff), the pull request only turns green when the tests pass and no piece is loose:

```bash
npm test && teeter --strict && gh signoff
```

### Several projects in one repository

Each file is judged by the tests of the project it is in, and by those of the projects around it. A Go server with a web app in `web` runs `go test ./...` and `pnpm test`. To check one project only, run Teeter in its folder.

### Bring files along

Tests run in a copy without ignored files. If yours need some, such as `.env`, list them in `.worktreeinclude` at the top of the repository, in the format of `.gitignore`. Claude Code uses the same file for its worktrees.

### Leave files out

List them in `.teeterignore` at the top of the repository. It works like `.gitignore`.

### Flags

| Flag | Use |
| --- | --- |
| `--test "make test"` | Test command, when the usual one is wrong |
| `--budget 5m` | Time to spend pulling pieces. The default is 3 minutes |
| `--workers 1` | Copies to test side by side. By default, Teeter picks a number that fits your cores and memory |
| `--strict` | Exit with 1 if any piece is loose, or 2 if some have no answer |
| `--json` | Print the report as JSON |
| `--markdown` | Print the report for a pull request comment |
| `--open` | Open the browser while the check runs |

`teeter open` also takes `--port`, `--host` and `--no-browser`.

## Speed

A check runs your tests many times, so it takes as long as they do. On a server with two cores:

| Change | v0.2.0 | v0.3.0 |
| --- | --- | --- |
| 614 added lines, Jest, 345 tests | 271 s | 177 s |
| 108 added lines, Go | 45 s | 30 s |

- The copy is in the same place each time, so your test runner's caches stay warm.
- For Jest, Vitest, pytest and Go, a few tests that are likely to notice go first. A piece is only loose after all tests pass without it.
- Several copies run at once if your cores and memory allow it. Small changes and suites slower than about 20 seconds stay with one. Your tests have to pass in all of them at the same moment first. If they fail, Teeter stays with one copy in this project. If they share a database, use `--workers 1` from the start.
- Results are kept, so a check that ran out of time goes on where it stopped.

## What it touches

- **Your repository:** nothing, until you choose "Take it out". Checks run in temporary copies, which are deleted afterwards. Folders such as `node_modules` and `.venv` are linked, not copied, so a test that writes inside an installed package writes to yours. Files listed in `.worktreeinclude` are copied.
- **Your test command:** it runs many times, with your user's access. If your tests write to a shared database or call a paid service, every pull does too, and several copies can write at once unless you pass `--workers 1`. Use `--test` to pick a safe subset.
- **`~/.local/state/teeter`:** reports, decisions, earlier results and the last `--test` command for each project, including the code of the pieces. `$XDG_STATE_HOME` and `$TEETER_HOME` move it.
- **Agent settings:** `connect` runs the agent's own `mcp add` command. `watch` edits the agent's settings file in the project.
- **Network:** Teeter sends nothing anywhere. `teeter open` listens on `127.0.0.1` and needs the key in the printed address. `--host` lets other devices in over plain HTTP, so use it only on a network you trust.

To remove it:

```bash
teeter disconnect claude
```

The next command also deletes any code you took out and did not put back.

```bash
rm -r ~/.local/state/teeter ~/.local/bin/teeter
```

If you used `go install`, the file is `$(go env GOPATH)/bin/teeter`.

OpenCode has no command to remove an MCP server. Delete `teeter` under `mcp` in its config file.

## What it can't do

- **It does not know if code is right.** We asked an agent for free shipping on "orders of 50 or more". It counted items instead of money, wrote tests for that, and Teeter found nothing loose.
- **Loose does not mean useless.** It means no test noticed. Wording, logging and styles are often loose and fine.
- **It misses weak tests on tested code.** It removes code and does not alter it. A mutation tool finds `>=` that could be `>`. Teeter does not.
- **It is slower than mutation tools.** Three real changes took 15 to 55 seconds here, against 4 to 10 for [mutdiff](https://www.npmjs.com/package/mutdiff).
- **Your tests must pass first**, from a copy without ignored files. List the ones your tests need in `.worktreeinclude`.
- **Very flaky tests still get in the way.** When a single failing test is all that holds a piece, Teeter pulls it twice. If the answers differ, it says the piece is unclear. A test that fails twice by chance still counts.
- **Some changes are not judged:** deleted and binary files, package manifests, symbolic links, submodules, text that is not UTF-8, and folders named `build`, `dist` or `vendor`. Teeter lists each one. It leaves out documents, settings and data files, such as Markdown, JSON and YAML, without listing them.
- **"Take it out" refuses files that git checks out with Windows line endings.** Edit those by hand.
- **Python environments** are followed when they are named `.venv` or `venv`, or are active. Teeter uses the one nearest to the folder where the tests run. Any other can load your original code and make every piece look loose.
- **Windows is not supported.** It has only been run on Linux. Other than `go test`, Jest, `node:test` and shell scripts, test runners are covered by unit tests on their output format, not by real runs.

## How it compares

On three real changes, two of them [Docket](https://github.com/glamboyosa/docket) commits `f7946cb` and `de6b883`, Teeter found 43 edits that could go without a test noticing. mutdiff flagged 14 of them. mutdiff was faster, and found 6 weak spots that Teeter called held.

<details>
<summary>How it works</summary>

1. Teeter reads the change with git. Objects it needs go to a temporary folder, not your `.git`.
2. It copies the project there. Folders such as `node_modules` are linked. Links between workspace packages lead to the copy.
3. It runs your tests once. If they fail, it stops and shows why.
4. It takes out the whole change, then each file, then each edit. A file no test notices becomes one piece.
5. A larger piece that is held, or will not build without itself, is split into statements, so one tested line cannot vouch for forty untested ones.
6. If your `test` script is a plain call to Jest or Vitest and takes over 3 seconds, each piece first runs only the tests that import its file. A piece is only called loose after the full tests pass without it as well. Go does this itself, by caching the packages a piece does not touch.
7. Results are kept for each version of the code. A check that ran out of time carries on where it stopped.

Comments, docs, lockfiles, tests and TypeScript types are left out, because no test could hold them.

</details>

<details>
<summary>Development</summary>

The built web app in `web/dist` is committed, so `go install` needs no Node.js.

```bash
go vet ./... && go test ./...
```

```bash
cd web && pnpm install && pnpm typecheck && pnpm lint && pnpm test && pnpm build
```

The website is in `web/site`. `pnpm build:site` builds it, and `pnpm film` draws its film and share picture again.

To release, push a tag such as `v0.1.0`. GitHub Actions builds the downloads.

</details>

## Licence

[MIT](LICENSE). The button in the web app is adapted from [shadcn/ui](https://github.com/shadcn-ui/ui). Everything bundled is listed with its licence in [THIRD_PARTY_NOTICES.txt](THIRD_PARTY_NOTICES.txt).
