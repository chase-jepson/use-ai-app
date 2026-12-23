// Command use-ai-statusline is the status line helper for UseAI. Claude Code
// runs it as a status line command and gives it session data on stdin. It saves
// the plan limits from that data, and nothing else, for the app to show.
//
// On its own it prints a short status line. With --pass it prints its input
// unchanged, so it can sit in front of an existing status line command:
//
//	use-ai-statusline --config-dir "$HOME/.claude" --pass | my-status-line
package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"use-ai/internal/config"
	"use-ai/internal/limits"
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr, time.Now()))
}

// run always forwards the input with --pass, whatever else goes wrong: the
// user's own status line must not break because of this helper.
func run(args []string, stdin io.Reader, stdout, stderr io.Writer, now time.Time) int {
	pass := slices.Contains(args, "--pass") || slices.Contains(args, "-pass")
	input, readErr := io.ReadAll(stdin)

	reading, err := record(args, input, stderr, now)
	if err == nil {
		err = readErr
	}
	if pass {
		if err != nil {
			fmt.Fprintf(stderr, "use-ai-statusline: %v\n", err)
		}
		if _, err := stdout.Write(input); err != nil {
			return 1
		}
		return 0
	}
	if err != nil {
		// Claude Code shows stdout only, so a setup mistake has to go there.
		fmt.Fprintf(stdout, "UseAI: %v\n", err)
		return 0
	}
	fmt.Fprintln(stdout, summary(reading))
	return 0
}

func record(args []string, input []byte, stderr io.Writer, now time.Time) (limits.Reading, error) {
	flags := flag.NewFlagSet("use-ai-statusline", flag.ContinueOnError)
	flags.SetOutput(stderr)
	dirFlag := flags.String("config-dir", "", "the Claude Code folder whose settings run this helper")
	flags.Bool("pass", false, "print the input unchanged, for the next command")
	if err := flags.Parse(args); err != nil {
		return limits.Reading{}, err
	}
	configDir, err := namedFolder(*dirFlag)
	if err != nil {
		return limits.Reading{}, err
	}
	reading, err := limits.ParsePayload(input, now)
	if err != nil {
		return limits.Reading{}, err
	}
	if err := checkAccount(configDir, os.Getenv("CLAUDE_CONFIG_DIR"), limits.SessionFolder(input)); err != nil {
		return limits.Reading{}, fmt.Errorf("not saved: %w", err)
	}
	stateDir, err := config.Dir()
	if err != nil {
		return limits.Reading{}, err
	}
	return reading, limits.Update(limits.Path(stateDir, configDir), reading, now)
}

func namedFolder(named string) (string, error) {
	if named == "" {
		return "", errors.New("--config-dir is missing")
	}
	dir := expandHome(named)
	if info, err := os.Stat(dir); err != nil || !info.IsDir() {
		return "", fmt.Errorf("no such folder: %s", named)
	}
	return dir, nil
}

// checkAccount makes sure figures are never filed under the wrong account. The
// named folder alone proves nothing, because two folders can share one settings
// file. The session itself has two signs of its folder: CLAUDE_CONFIG_DIR, which
// is not set for ~/.claude and which Claude Code can remove, and the place of
// its transcript. There must be at least one, and every one must agree.
func checkAccount(named, fromEnv, fromTranscript string) error {
	signs := 0
	for _, folder := range []string{fromEnv, fromTranscript} {
		if folder == "" {
			continue
		}
		signs++
		if folder = expandHome(folder); !sameFolder(folder, named) {
			return fmt.Errorf("this session belongs to %s, not %s", folder, named)
		}
	}
	if signs == 0 {
		return errors.New("Claude Code did not say which account this session belongs to")
	}
	return nil
}

func expandHome(path string) string {
	if rest, ok := strings.CutPrefix(path, "~/"); ok {
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, rest)
		}
	}
	return path
}

func sameFolder(a, b string) bool {
	infoA, errA := os.Stat(a)
	infoB, errB := os.Stat(b)
	if errA == nil && errB == nil {
		return os.SameFile(infoA, infoB)
	}
	return filepath.Clean(a) == filepath.Clean(b)
}

// summary is the status line shown when the helper runs on its own.
func summary(r limits.Reading) string {
	var parts []string
	if r.FiveHour != nil {
		parts = append(parts, fmt.Sprintf("5h %.0f%%", math.Round(r.FiveHour.Percent)))
	}
	if r.SevenDay != nil {
		parts = append(parts, fmt.Sprintf("7d %.0f%%", math.Round(r.SevenDay.Percent)))
	}
	return strings.Join(parts, " · ")
}
