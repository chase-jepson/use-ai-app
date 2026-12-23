package main

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"use-ai/internal/config"
	"use-ai/internal/limits"
)

var now = time.Date(2026, 7, 1, 14, 14, 0, 0, time.UTC)

// input is what a session of the account in configDir sends.
func input(configDir string, percent int) string {
	return inputWithTranscript(filepath.Join(configDir, "projects", "-work", "abc.jsonl"), percent)
}

func inputWithTranscript(path string, percent int) string {
	return fmt.Sprintf(`{"cwd":"/work","transcript_path":%q,"rate_limits":{"five_hour":{"used_percentage":%d.4,"resets_at":%d}}}`+"\n",
		path, percent, now.Add(time.Hour).Unix())
}

// newHome makes a throwaway home with two Claude Code folders.
func newHome(t *testing.T) (personal, work string) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	personal, work = filepath.Join(home, ".claude"), filepath.Join(home, ".claude-work")
	for _, dir := range []string{personal, work} {
		if err := os.Mkdir(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return personal, work
}

func call(t *testing.T, stdin string, args ...string) (stdout, stderr string, code int) {
	t.Helper()
	var out, errOut bytes.Buffer
	code = run(args, strings.NewReader(stdin), &out, &errOut, now)
	return out.String(), errOut.String(), code
}

func stored(t *testing.T, configDir string) limits.Record {
	t.Helper()
	state, err := config.Dir()
	if err != nil {
		t.Fatal(err)
	}
	record, err := limits.Load(limits.Path(state, configDir))
	if err != nil {
		t.Fatal(err)
	}
	return record
}

func TestSeveralAccountsAreKeptApart(t *testing.T) {
	personal, work := newHome(t)
	call(t, input(personal, 10), "--config-dir", personal)
	call(t, input(work, 70), "--config-dir", work)

	if got := stored(t, personal).FiveHour; got == nil || got.Percent != 10.4 {
		t.Errorf("personal = %+v", got)
	}
	if got := stored(t, work).FiveHour; got == nil || got.Percent != 70.4 {
		t.Errorf("work = %+v", got)
	}
}

func TestPrintsAShortStatusLineOnItsOwn(t *testing.T) {
	personal, _ := newHome(t)
	if out, _, code := call(t, input(personal, 23), "--config-dir", personal); out != "5h 23%\n" || code != 0 {
		t.Errorf("out = %q, code %d", out, code)
	}
	if out, _, code := call(t, `{"cwd":"/work","transcript_path":"`+personal+`/projects/-work/abc.jsonl"}`, "--config-dir", personal); strings.TrimSpace(out) != "" || code != 0 {
		t.Errorf("before the first reply: out = %q, code %d", out, code)
	}
}

// With --pass the next command must get exactly what Claude Code sent, even
// when the helper cannot use it.
func TestPassForwardsInputUnchanged(t *testing.T) {
	personal, _ := newHome(t)
	for name, c := range map[string]struct {
		stdin string
		args  []string
	}{
		"normal":         {input(personal, 23), []string{"--config-dir", personal, "--pass"}},
		"not json":       {"not json", []string{"--config-dir", personal, "--pass"}},
		"empty":          {"", []string{"--config-dir", personal, "--pass"}},
		"missing folder": {input(personal, 23), []string{"--config-dir", "/no/such/folder", "--pass"}},
		"no folder":      {input(personal, 23), []string{"--pass"}},
		"unknown flag":   {input(personal, 23), []string{"--nonsense", "--pass"}},
	} {
		if out, _, code := call(t, c.stdin, c.args...); out != c.stdin || code != 0 {
			t.Errorf("%s: out = %q, code %d", name, out, code)
		}
	}
	if stored(t, personal).FiveHour == nil {
		t.Error("--pass did not save the limits")
	}
}

func TestPassSurvivesAnUnwritableStateFolder(t *testing.T) {
	personal, _ := newHome(t)
	if err := os.WriteFile(filepath.Join(os.Getenv("HOME"), "Library"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	out, errOut, code := call(t, input(personal, 23), "--config-dir", personal, "--pass")
	if out != input(personal, 23) || code != 0 || errOut == "" {
		t.Errorf("out = %q, stderr = %q, code %d", out, errOut, code)
	}
}

func TestSetupMistakesAreVisible(t *testing.T) {
	personal, _ := newHome(t)
	for _, args := range [][]string{nil, {"--config-dir", "/no/such/folder"}} {
		if out, _, _ := call(t, input(personal, 23), args...); !strings.HasPrefix(out, "UseAI: ") {
			t.Errorf("args %v: out = %q, want a visible message", args, out)
		}
	}
}

// Two folders can share one settings file, so the folder named in the command
// is not always the folder of the session. Figures must never be filed under
// the wrong account; without proof of the account, nothing is filed.
func TestFiguresAreFiledOnlyUnderTheirOwnAccount(t *testing.T) {
	type sessions struct {
		name        string
		transcript  string // folder the transcript is in; "" = field absent
		env         string // CLAUDE_CONFIG_DIR; "" = not set
		named       string
		wantsStored bool
	}
	personal, work := newHome(t)
	for _, c := range []sessions{
		{"own folder, no variable", personal, "", personal, true},
		{"own folder, variable set", work, work, work, true},
		{"own folder, variable removed by the env scrub", work, "", work, true},
		{"variable only", "", work, work, true},

		{"shared file names work, session is personal", personal, "", work, false},
		{"shared file names personal, session is work, variable removed", work, "", personal, false},
		{"shared file names personal, session is work", work, work, personal, false},
		{"transcript and variable disagree", personal, work, work, false},
		{"transcript and variable disagree the other way", personal, work, personal, false},
		{"variable only, other folder", "", work, personal, false},
		{"nothing says which account", "", "", personal, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Setenv("HOME", filepath.Join(t.TempDir(), "state")) // a new, empty store
			t.Setenv("CLAUDE_CONFIG_DIR", c.env)
			stdin := input(c.transcript, 70)
			if c.transcript == "" {
				stdin = inputWithTranscript("", 70)
			}
			out, _, _ := call(t, stdin, "--config-dir", c.named)
			for _, dir := range []string{personal, work} {
				got := stored(t, dir).FiveHour != nil
				if want := c.wantsStored && dir == c.named; got != want {
					t.Errorf("stored for %s = %v, want %v", filepath.Base(dir), got, want)
				}
			}
			if refused := strings.HasPrefix(out, "UseAI: not saved"); refused == c.wantsStored {
				t.Errorf("output = %q", out)
			}
		})
	}
}

// Only the documented place, <folder>/projects/<project>/<session>.jsonl, says
// which account a transcript belongs to.
func TestTranscriptElsewhereProvesNothing(t *testing.T) {
	personal, _ := newHome(t)
	for _, path := range []string{
		"/path/to/transcript.jsonl", "transcript.jsonl", personal + "/abc.jsonl",
		personal + "/projects/abc.jsonl", personal + "/other/-work/abc.jsonl",
	} {
		call(t, inputWithTranscript(path, 70), "--config-dir", personal)
		if stored(t, personal).FiveHour != nil {
			t.Fatalf("transcript %s was taken as proof", path)
		}
	}
}

// A folder can be reached under two names, and can itself lie in a folder
// called projects.
func TestSameFolderUnderAnotherName(t *testing.T) {
	personal, _ := newHome(t)
	link := filepath.Join(t.TempDir(), "projects")
	if err := os.Symlink(personal, link); err != nil {
		t.Fatal(err)
	}
	call(t, input(link, 70), "--config-dir", personal+"/", "--pass")
	if stored(t, personal).FiveHour == nil {
		t.Error("a link to the folder was refused")
	}
}

func TestHomeShortcutIsAccepted(t *testing.T) {
	personal, _ := newHome(t)
	call(t, input(personal, 23), "--config-dir", "~/.claude")
	if stored(t, personal).FiveHour == nil {
		t.Error("~/.claude was not understood")
	}
}
