# Setting up Teeter: instructions for coding agents

You are a coding agent, and your user wants Teeter set up. Follow these steps in order. Run the commands yourself, except where a step says the user must do it.

Teeter finds the parts of a code change that no test checks. It takes each piece out of the change, one at a time, in a temporary copy, and runs the project's tests. If they still pass, the piece is "loose". Source and full docs: https://github.com/glamboyosa/teeter

## 1. Check the prerequisites

You need macOS or Linux, and `git`. The project must be a git repository, and its tests must pass before you start.

Teeter runs the test command many times. If the tests write to a shared database or call a paid service, stop and ask the user which tests are safe to repeat.

## 2. Install

```bash
curl -fsSL https://teeter.glamboyosa.xyz/install.sh | sh
```

This puts one file in `~/.local/bin/teeter`. If it says that folder is not on `PATH`, use the full path for the rest of this guide and show the user the line it printed. Do not edit their shell profile yourself.

```bash
teeter version
```

Run the installer again to update.

## 3. Connect yourself over MCP

Run the one that matches you:

```bash
teeter connect claude
```

```bash
teeter connect codex
```

```bash
teeter connect opencode
```

For any other agent, add an MCP server that runs `teeter mcp`.

If it says that teeter already exists, you are already connected.

The tools appear in your next session. Tell the user to start a new one. Until then, use the command line.

| Tool              | Use                                                    |
| ----------------- | ------------------------------------------------------ |
| `check_change`    | Check the current change. Call it after you finish one |
| `check_result`    | Read the result of a check that is still running       |
| `requested_tests` | Read the tests the user asked for                      |

The tools only reach projects inside the repository or folder you started in. They take no test command: if Teeter picks the wrong one, ask the user to run `teeter --test "make test"` in that folder once, and later checks of it use that.

## 4. Run a first check

From the project folder:

```bash
teeter --budget 60s
```

If time runs out, run it again. It carries on where it stopped.

This checks everything since the branch left `main`, plus uncommitted work. If there is nothing there, it checks the last commit. To check something else, name it: `teeter abc123` or `teeter main...HEAD`.

If the tests fail because an ignored file such as `.env` is missing, ask the user whether you may list it in `.worktreeinclude`. If Teeter picks the wrong test command, ask the user which one to use, then name it: `teeter --test "make test"`. Teeter remembers it for that folder, and later checks by its tools use it. If the tests write to a shared database, add `--workers 1`, because Teeter can run several copies of them at once. For output you can parse, add `--json`.

## 5. Act on loose pieces

For each loose piece, do one of these:

- Write a test that fails without it.
- Tell the user why it does not need one. Wording and logging often do not.

Do not delete a loose piece to make it disappear. Loose means that no test noticed, not that the code is unneeded. Do not write a test that only repeats the code.

Then run `teeter` again. A piece is covered only when Teeter takes it out and a test fails.

## 6. Offer to check every change

Ask the user whether Teeter should check your work each time you finish in this project. If they agree, run one of these there:

```sh
teeter watch claude
teeter watch codex
```

For Codex, tell the user to type `/hooks` and trust the new hook. If the hook sends you back, act on the loose pieces as in step 5. `teeter unwatch claude` takes it out.

## 7. Tell the user

Say how many pieces were loose and what you did about each one. Then tell them to run this to see the result and ask for more tests:

```bash
teeter open
```

It opens a page on their own computer. Teeter sends nothing anywhere.

## Remove it

This also deletes any code the user took out with Teeter and did not put back, so ask them first.

```bash
teeter disconnect claude
```

```bash
rm -r ~/.local/state/teeter ~/.local/bin/teeter
```

Use `teeter disconnect codex` for Codex. OpenCode has no command for this, so delete `teeter` under `mcp` in its config file.
