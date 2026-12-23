package codex

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// fakeCodex writes a script that stands in for the Codex program. The real one
// is never started by a test.
func fakeCodex(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "codex")
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+body), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

func oneLine(t *testing.T, raw []byte) string {
	t.Helper()
	var out bytes.Buffer
	if err := json.Compact(&out, raw); err != nil {
		t.Fatal(err)
	}
	return out.String()
}

const answerHandshake = `read a; echo '{"id":0,"result":{"userAgent":"x"}}'; read b; read c; `

func TestReadLimitsFollowsTheDocumentedExchange(t *testing.T) {
	log := filepath.Join(t.TempDir(), "log")
	bin := fakeCodex(t, `echo "$* CODEX_HOME=$CODEX_HOME" > "`+log+`"
read a; echo "$a" >> "`+log+`"; echo '{"id":0,"result":{}}'
read b; echo "$b" >> "`+log+`"
read c; echo "$c" >> "`+log+`"
echo 'a stray line of text'
echo '{"method":"remoteControl/status/changed","params":{"status":"disabled"}}'
echo '{"method":"some/request","id":1,"params":{}}'
echo '{"id":7,"result":{"rateLimits":null}}'
echo '{"id":1,"result":`+oneLine(t, fixture(t, "limits-two-windows.json"))+`}'
cat > /dev/null
`)
	got, err := NewClient().ReadLimits(context.Background(), bin, "/tmp/codex-work")
	if err != nil {
		t.Fatal(err)
	}
	if got.Session == nil || got.Session.Percent != 37 {
		t.Errorf("session = %+v", got.Session)
	}

	raw, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
	if len(lines) != 4 || lines[0] != "app-server CODEX_HOME=/tmp/codex-work" {
		t.Fatalf("command and messages:\n%s", raw)
	}
	for i, want := range []string{"initialize", "initialized", "account/rateLimits/read"} {
		var m struct {
			Method string
			ID     *int
			Params struct {
				ClientInfo struct{ Name, Version string }
			}
		}
		if err := json.Unmarshal([]byte(lines[i+1]), &m); err != nil {
			t.Fatal(err)
		}
		if m.Method != want || (m.ID == nil) != (want == "initialized") {
			t.Errorf("message %d = %s, want method %s", i, lines[i+1], want)
		}
		if want == "initialize" && (m.Params.ClientInfo.Name == "" || m.Params.ClientInfo.Version == "") {
			t.Errorf("client does not identify itself: %s", lines[i+1])
		}
	}
}

func TestReadLimitsWithoutTheProgram(t *testing.T) {
	for _, bin := range []string{"", "/no/such/codex"} {
		if _, err := NewClient().ReadLimits(context.Background(), bin, "/tmp/a"); !errors.Is(err, ErrNotInstalled) {
			t.Errorf("bin %q: err = %v, want ErrNotInstalled", bin, err)
		}
	}
}

func TestReadLimitsSignedOut(t *testing.T) {
	for _, text := range []string{
		"codex account authentication required to read rate limits",
		"chatgpt authentication required to read rate limits",
	} {
		bin := fakeCodex(t, answerHandshake+`echo '{"error":{"code":-32600,"message":"`+text+`"},"id":1}'`)
		if _, err := NewClient().ReadLimits(context.Background(), bin, "/tmp/a"); !errors.Is(err, ErrSignedOut) {
			t.Errorf("%q: err = %v, want ErrSignedOut", text, err)
		}
	}
}

func TestReadLimitsWithABrokenProgram(t *testing.T) {
	for name, body := range map[string]string{
		"exits at once":            `exit 1`,
		"leaves after handshake":   answerHandshake,
		"talks nonsense":           `echo hello; echo '{"id":"x"}'; echo '[]'`,
		"refuses the handshake":    `read a; echo '{"id":0,"error":{"code":-32600,"message":"no"}}'`,
		"older, unknown request":   answerHandshake + `echo '{"id":1,"error":{"code":-32600,"message":"Invalid request: unknown variant"}}'`,
		"answer without limits":    answerHandshake + `echo '{"id":1,"result":{}}'`,
		"answer is not an object":  answerHandshake + `echo '{"id":1,"result":"full"}'`,
		"answer is missing result": answerHandshake + `echo '{"id":1}'`,
	} {
		got, err := NewClient().ReadLimits(context.Background(), fakeCodex(t, body), "/tmp/a")
		if err == nil {
			t.Errorf("%s: no error, got %+v", name, got)
		}
		if errors.Is(err, ErrSignedOut) || errors.Is(err, ErrNotInstalled) {
			t.Errorf("%s: misleading error %v", name, err)
		}
	}
	notRunnable := filepath.Join(t.TempDir(), "codex")
	if err := os.WriteFile(notRunnable, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := NewClient().ReadLimits(context.Background(), notRunnable, "/tmp/a"); err == nil {
		t.Error("a file that cannot run gave no error")
	}
}

// A program that hangs must not hang the app, nor stay behind: it may be a
// script whose child holds the output open.
func TestReadLimitsStopsAProgramThatHangs(t *testing.T) {
	pidFile := filepath.Join(t.TempDir(), "pid")
	bin := fakeCodex(t, `sleep 300 & echo $! > "`+pidFile+`"; wait`)
	client := &Client{Timeout: 500 * time.Millisecond}

	started := time.Now()
	_, err := client.ReadLimits(context.Background(), bin, "/tmp/a")
	if err == nil || !strings.Contains(err.Error(), "did not answer") {
		t.Errorf("err = %v", err)
	}
	if took := time.Since(started); took > 5*time.Second {
		t.Errorf("took %v", took)
	}
	raw, err := os.ReadFile(pidFile)
	if err != nil {
		t.Fatal(err)
	}
	if isRunning(t, strings.TrimSpace(string(raw))) {
		t.Error("the child process is still running")
	}
}

// Some versions could ignore the closed input. The answer still counts.
func TestReadLimitsKeepsTheAnswerOfAProgramThatWillNotLeave(t *testing.T) {
	bin := fakeCodex(t, answerHandshake+`echo '{"id":1,"result":`+oneLine(t, fixture(t, "limits-weekly-only.json"))+`}'; sleep 300`)
	started := time.Now()
	got, err := NewClient().ReadLimits(context.Background(), bin, "/tmp/a")
	if err != nil || got.Weekly == nil {
		t.Errorf("got %+v, %v", got, err)
	}
	if took := time.Since(started); took > 10*time.Second {
		t.Errorf("took %v", took)
	}
}

func isRunning(t *testing.T, pid string) bool {
	t.Helper()
	n, err := strconv.Atoi(pid)
	if err != nil {
		t.Fatal(err)
	}
	for range 50 {
		if syscall.Kill(n, 0) != nil {
			return false
		}
		time.Sleep(20 * time.Millisecond)
	}
	return true
}
