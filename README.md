# UseAI

A small always-on-top macOS widget that shows your **Claude and Codex plan
limits** across several accounts: how much of the 5-hour session and of the
weekly limit is used, when each resets, and how old the number is.

This is a personal project. There is no packaged download; you build it from
source.

**Unofficial. Not affiliated with, or endorsed by, Anthropic or OpenAI.**
"Claude", "Claude Code", "Codex" and "ChatGPT" belong to their owners and appear
here only to name what the app shows.

## What it reads, and from where

| Numbers | Source |
|---|---|
| Claude session and weekly limit | The `rate_limits` data that Claude Code gives to a [status line command](https://code.claude.com/docs/en/statusline). A small helper saves it. **You set this up yourself**, see below |
| Codex limits and plan | The official Codex program. The app starts `codex app-server` and sends its documented [`account/rateLimits/read`](https://learn.chatgpt.com/docs/app-server) request |
| Claude token counts, model mix, 7-day bars | Claude Code's transcripts on your Mac, in each account's `projects` folder. The app adds up the token numbers and keeps none of the text. Anthropic calls this format internal, so an update can break these counts |
| Service status | The public pages status.claude.com and status.openai.com |

The app does not read a password, token or Keychain item, and does not sign in
for you. The status pages are the only addresses it contacts itself. The Codex
program contacts OpenAI with its own sign-in, as it always does.

## What it cannot show

- **Claude numbers before your first reply.** Claude Code reports them only after
  the first reply in a session, and only on a Pro, Max or Ultra plan.
- **Claude use from elsewhere.** Use on claude.ai or another computer appears
  with your next Claude Code reply on this Mac. Each row says how old it is,
  such as "as of 2:14 PM".
- **A percentage after a reset.** When a reset time has passed, the row says so
  and waits for new numbers. It does not keep showing the old one.
- **The Claude plan name, and Claude's weekly limit per model.** Claude Code does
  not report them to a status line.
- **Codex limits other than session and weekly.** Codex can also report a weekly
  limit for one model; that gets its own row.

## Set up the Claude numbers

Install the app first (see [Build and test](#build-and-test)). Then change the
settings file of each Claude Code account. The app never edits that file.

**1. Make a copy of the settings file.** `-n` keeps an earlier copy, so it is safe
to run this twice.

```bash
cp -n ~/.claude/settings.json ~/.claude/settings.json.before-use-ai
```

If it says "No such file or directory", you have no settings file yet. Create
`~/.claude/settings.json` with this in it, and go to step 3:

```json
{
  "statusLine": {
    "type": "command",
    "command": "/Applications/UseAI.app/Contents/MacOS/use-ai-statusline --config-dir \"$HOME/.claude\""
  }
}
```

**2. Open `~/.claude/settings.json`** and look for `"statusLine"`.

*If it is not there*, add it next to the other settings:

```json
"statusLine": {
  "type": "command",
  "command": "/Applications/UseAI.app/Contents/MacOS/use-ai-statusline --config-dir \"$HOME/.claude\""
}
```

The helper then also prints a short status line, such as `5h 24% · 7d 41%`.

*If you already have one*, keep it. Put the helper in front of your own command,
and your command inside `{ …; }`:

```json
"command": "/Applications/UseAI.app/Contents/MacOS/use-ai-statusline --config-dir \"$HOME/.claude\" --pass | { YOUR COMMAND; }"
```

With `--pass` the helper hands the data on unchanged, so your status line looks
the same as before.

**3. Send a message in Claude Code.** The numbers appear in the app a few seconds
after the reply.

**More accounts:** do all of this in each folder, for example with
`~/.claude-work/settings.json`, and name that folder in the command:
`--config-dir \"$HOME/.claude-work\"`.

**The helper saves numbers only when it is sure of the account.** It compares the
folder in the command with `CLAUDE_CONFIG_DIR`, if set, and with the place of the
session's transcript. If they differ, or if neither is there, it saves nothing and
says why: in the status line, or with `--pass` in `claude --debug`. So if two
folders share one settings file, only the account named in it gets numbers.

If nothing appears, check that Claude Code shows a status line at all: it needs a
trusted folder, and a status line in a project's own settings replaces yours.

### How old the numbers are

"as of 2:14 PM" is the time of the last Claude Code reply. The helper works it out
from the prompt cache times that Claude Code 2.1.251 and later send. Without them
it uses the time it received the numbers, and the app says "as of **about**
2:14 PM". That can be later than the real time, because an idle session can send
old numbers again.

### What the helper saves

One file per account in `~/Library/Application Support/use-ai/claude-limits/`,
which only your user can read. It holds the two percentages, their reset times
the time they were measured, and whether that time is an estimate. An empty `.lock` file sits beside it. Nothing else
from the session is saved, and the helper contacts no one.

### Undo

Do this before you delete the app, or your status line goes blank. **Repeat steps 1
to 3 for each folder you changed**, for example `~/.claude-work`.

1. See what you changed:

   ```bash
   diff ~/.claude/settings.json.before-use-ai ~/.claude/settings.json
   ```

2. In `~/.claude/settings.json`, put `"statusLine"` back as it was in the copy, or
   delete the entry if there was none. If you created the file in step 1 of the
   setup and it holds nothing else, delete the file.
3. Delete the copy, if you made one:

   ```bash
   rm ~/.claude/settings.json.before-use-ai
   ```

Then, once, delete the saved numbers of all accounts:

```bash
rm -r "$HOME/Library/Application Support/use-ai/claude-limits"
```

## Using it

One card per account, grouped by provider. Cards and sections collapse. A
notification and sound tell you when a limit crosses 75% or 90%: once per window,
remembered across restarts. The alert says how old the number is, and a limit that
has reset since gives none. The menu bar icon shows no numbers. Optional quiet hours defer them.

The window has no frame. Drag it anywhere. The menu bar icon brings it back.
Shortcuts: Settings ⌘, · Refresh ⌘R · Always on Top ⌘T · Hide Window ⌘W.
Launch at login is optional and needs macOS 13 or later.

New Claude numbers show within seconds. The token counts beside them can lag by
about a minute. Codex is asked every 10 minutes, and
right after a reset. You can change the interval in Settings.

## Accounts and configuration

Accounts are found at launch while the config file lists none: `~/.claude` and
`~/.claude-*` for Claude, `~/.codex` and `~/.codex-*` for Codex. At least one
Claude account is required. If the app says "no accounts configured", start Claude
Code once and relaunch the app. Labels come from the folder name. A second
"Personal" becomes "Personal 2".

The Settings panel covers most options. Accounts and the path to Codex are in
`~/Library/Application Support/use-ai/config.json`, which the app creates on first
run. Relaunch the app after you edit the file. A shortened example:

```json
{
  "accounts": [
    { "label": "Personal", "configDir": "/Users/you/.claude" },
    { "label": "Work", "configDir": "/Users/you/.claude-work" }
  ],
  "codexAccounts": [
    { "label": "Personal", "configDir": "/Users/you/.codex" }
  ],
  "codexBin": "/opt/homebrew/bin/codex",
  "pollSeconds": 600,
  "alerts": {
    "session": true,
    "weekly": true,
    "thresholds": [75, 90],
    "quietHours": { "enabled": false, "start": "23:00", "end": "08:00" }
  },
  "alwaysOnTop": true
}
```

The app was once called "Use Claude". On first launch it moves an old
`use-claude` support directory to the new name.

## Build and test

You need macOS 12 or later, Go 1.25 or later (Go 1.27 needs macOS 13), the
Xcode command line tools, and the [Wails](https://wails.io) v2 CLI:

```bash
go install github.com/wailsapp/wails/v2/cmd/wails@v2.13.0
export PATH="$PATH:$(go env GOPATH)/bin"   # so that make can find wails
```

```bash
git clone https://github.com/chase-jepson/use-ai-app.git
cd use-ai-app
make test      # unit tests
make build     # builds build/bin/use-ai.app, with the helper inside
make install   # builds, then installs /Applications/UseAI.app
```

- The tests use temporary folders, invented data, local test servers and a script
  in place of the Codex program. They do not read your accounts or call a live
  service.
- `make build` signs the app with the first code-signing identity on your Mac, or
  with a local signature if there is none. Wails also runs a helper build of the
  app during the build, which creates the config file above if it does not exist.
- `make install` replaces `/Applications/UseAI.app` and deletes the old
  `/Applications/Use Claude.app`.

## What is left out

This repo starts from a snapshot. Earlier commit history, internal planning
notes and local tool settings are not included.

## License

[MIT](LICENSE)
