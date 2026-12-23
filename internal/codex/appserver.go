package codex

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

const (
	initializeID = 0
	limitsID     = 1

	maxMessageBytes = 8 << 20
	maxErrorChars   = 160

	defaultTimeout = 30 * time.Second
	exitGrace      = 2 * time.Second
)

// Client asks the Codex program for limits.
type Client struct {
	Timeout time.Duration // for one whole exchange
}

// NewClient returns a client with a sane timeout.
func NewClient() *Client {
	return &Client{Timeout: defaultTimeout}
}

type message struct {
	ID     *int            `json:"id"`
	Method string          `json:"method"`
	Result json.RawMessage `json:"result"`
	Error  *struct {
		Message string `json:"message"`
	} `json:"error"`
}

// ReadLimits runs bin for one account. codexHome selects the account.
func (c *Client) ReadLimits(ctx context.Context, bin, codexHome string) (Limits, error) {
	if bin == "" {
		return Limits{}, ErrNotInstalled
	}
	ctx, cancel := context.WithTimeout(ctx, c.Timeout)
	defer cancel()

	cmd := exec.CommandContext(ctx, bin, "app-server")
	cmd.Dir = "/" // no project folder, so no project settings
	cmd.Env = append(os.Environ(),
		"CODEX_HOME="+codexHome,
		// Apps start with a short PATH. An npm-installed codex is a script that
		// needs node, which is normally installed beside it.
		"PATH="+filepath.Dir(bin)+":"+os.Getenv("PATH"))
	// Codex can be a script that starts another program: stop the whole group.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = exitGrace

	stdin, err := cmd.StdinPipe()
	if err != nil {
		return Limits{}, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return Limits{}, err
	}
	if err := cmd.Start(); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return Limits{}, ErrNotInstalled
		}
		return Limits{}, fmt.Errorf("could not start codex: %w", err)
	}

	result, err := exchange(stdin, stdout)
	timedOut := errors.Is(ctx.Err(), context.DeadlineExceeded)
	stop(cmd, stdin, cancel)
	if err != nil {
		if timedOut {
			return Limits{}, fmt.Errorf("codex did not answer within %s", c.Timeout)
		}
		return Limits{}, err
	}
	return parseLimits(result)
}

// stop ends the program: closing its input asks it to leave, and after a short
// wait it is killed.
func stop(cmd *exec.Cmd, stdin io.Closer, kill context.CancelFunc) {
	stdin.Close()
	timer := time.AfterFunc(exitGrace, kill)
	defer timer.Stop()
	_ = cmd.Wait() // the answer is already in hand; the exit status adds nothing
}

// exchange does the documented handshake and returns the limits result.
// Messages are JSON objects, one per line.
func exchange(stdin io.Writer, stdout io.Reader) (json.RawMessage, error) {
	send := json.NewEncoder(stdin)
	lines := bufio.NewScanner(stdout)
	lines.Buffer(make([]byte, 0, 64<<10), maxMessageBytes)

	// Write errors are not reported by themselves: if the program is gone, the
	// read that follows says so more clearly.
	_ = send.Encode(map[string]any{
		"method": "initialize", "id": initializeID,
		"params": map[string]any{"clientInfo": map[string]string{
			"name": "use_ai", "title": "UseAI", "version": "0.2.0",
		}},
	})
	if _, err := awaitReply(lines, initializeID); err != nil {
		return nil, err
	}
	_ = send.Encode(map[string]any{"method": "initialized"})
	_ = send.Encode(map[string]any{"method": "account/rateLimits/read", "id": limitsID})
	return awaitReply(lines, limitsID)
}

// awaitReply skips notifications, and anything that is not a message, until the
// reply with this id arrives.
func awaitReply(lines *bufio.Scanner, id int) (json.RawMessage, error) {
	for lines.Scan() {
		var m message
		if json.Unmarshal(lines.Bytes(), &m) != nil || m.ID == nil || *m.ID != id || m.Method != "" {
			continue
		}
		if m.Error != nil {
			return nil, replyError(m.Error.Message)
		}
		return m.Result, nil
	}
	return nil, errors.New("codex stopped without an answer")
}

func replyError(text string) error {
	if strings.Contains(text, "authentication required") {
		return ErrSignedOut
	}
	text = strings.Join(strings.Fields(text), " ")
	if runes := []rune(text); len(runes) > maxErrorChars {
		text = string(runes[:maxErrorChars]) + "…"
	}
	return fmt.Errorf("codex: %s", text)
}
