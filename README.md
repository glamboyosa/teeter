# Teeter

Teeter shows which parts of a code change no test protects. It deletes each piece, one at a time, and runs your tests. If they still pass, no test would notice that piece going missing.

Coverage says a test ran a line. Teeter says a test would fail without it. On [one Docket commit](https://github.com/glamboyosa/docket/commit/f7946cb) every test passes, yet 15 of 27 pieces can each be deleted without a failure. Go's coverage report marks 9 of those 15 as fully covered.

It is a Go command line tool with a local web app and an MCP server, so you and your coding agent see the same result.

![A change shown as a tower of blocks. Orange blocks are pieces no test holds.](docs/tower.png)

## Install

macOS and Linux:

```bash
curl -fsSL https://teeter.glamboyosa.xyz/install.sh | sh
```

This downloads the [latest release](https://github.com/glamboyosa/teeter/releases), checks its checksum, and puts one file in `~/.local/bin/teeter`. The web app is inside it. Run it again to update.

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

### With an agent

```bash
teeter connect claude
```

This also works for `codex` and `opencode`. The agent gets three tools: `check_change`, `check_result` and `requested_tests`. A request counts as covered only when a new check sees a test fail without that piece. The agent cannot mark it done.

Start a new agent session after connecting. To hand over the tests you asked for, say: "Write the tests I asked for in Teeter."

### Flags

| Flag | Use |
| --- | --- |
| `--test "make test"` | Test command, when the usual one is wrong |
| `--budget 5m` | Time to spend pulling pieces. The default is 3 minutes |
| `--workers 2` | Copies to test side by side. The default is 1 |
| `--strict` | Exit with 1 if any piece is loose, or 2 if time ran out first |
| `--json` | Print the report as JSON |
| `--open` | Open the browser while the check runs |

`teeter open` also takes `--port`, `--host` and `--no-browser`.

## What it touches

- **Your repository:** nothing, until you choose "Take it out". Checks run in a temporary copy, which is deleted afterwards. Folders such as `node_modules` and `.venv` are linked, not copied, so a test that writes inside an installed package writes to yours.
- **Your test command:** it runs many times, with your user's access. If your tests write to a shared database or call a paid service, every pull does too. Use `--test` to pick a safe subset.
- **`~/.local/state/teeter`:** reports, decisions and earlier results for each project, including the code of the pieces. `$XDG_STATE_HOME` and `$TEETER_HOME` move it.
- **Agent settings:** `connect` runs the agent's own `mcp add` command. A connected agent can choose the test command that Teeter runs.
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
- **Your tests must pass first**, from a copy without ignored files. Tests that need a `.env` file or a build folder will fail there.
- **Flaky tests give wrong answers.** Each pull runs once.
- **Some changes are not judged:** deleted and binary files, package manifests, symbolic links, submodules, text that is not UTF-8, and folders named `build`, `dist` or `vendor`. Teeter lists each one.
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
6. Results are kept for each version of the code. A check that ran out of time carries on where it stopped.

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
