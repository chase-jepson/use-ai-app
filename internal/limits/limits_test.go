package limits

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
)

var now = time.Date(2026, 7, 1, 14, 14, 0, 0, time.UTC)

func in(d time.Duration) time.Time { return now.Add(d) }

// The shape is the documented example; the values are made up.
func payload(limits, cache string) []byte {
	return []byte(`{"cwd":"/work/secret-project","session_id":"abc123","session_name":"private name",
		"transcript_path":"/path/to/transcript.jsonl","model":{"id":"claude-example","display_name":"Example"},
		"cost":{"total_cost_usd":0.01}` + limits + cache + `}`)
}

func rateLimits(five float64, fiveReset time.Time, seven float64, sevenReset time.Time) string {
	return fmt.Sprintf(`,"rate_limits":{"five_hour":{"used_percentage":%v,"resets_at":%d},"seven_day":{"used_percentage":%v,"resets_at":%d}}`,
		five, fiveReset.Unix(), seven, sevenReset.Unix())
}

func cacheUntil(ttl string, at time.Time) string {
	return fmt.Sprintf(`,"prompt_cache":{"warm":true,"ttl":%q,"expires_at":%d}`, ttl, at.Unix())
}

func mustParse(t *testing.T, raw []byte) Reading {
	t.Helper()
	r, err := ParsePayload(raw, now)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestParsePayloadReadsBothLimits(t *testing.T) {
	r := mustParse(t, payload(rateLimits(23.5, in(time.Hour), 41.2, in(50*time.Hour)), cacheUntil("1h", in(50*time.Minute))))

	if r.FiveHour == nil || r.FiveHour.Percent != 23.5 || !r.FiveHour.ResetsAt.Equal(in(time.Hour)) {
		t.Errorf("five hour = %+v", r.FiveHour)
	}
	if r.SevenDay == nil || r.SevenDay.Percent != 41.2 || !r.SevenDay.ResetsAt.Equal(in(50*time.Hour)) {
		t.Errorf("seven day = %+v", r.SevenDay)
	}
	if want := in(-10 * time.Minute); !r.MeasuredAt.Equal(want) {
		t.Errorf("measured at %v, want %v", r.MeasuredAt, want)
	}
}

// Before the first reply, with an API key, or on another provider there is no
// rate_limits object. Each limit can also be missing on its own.
func TestParsePayloadToleratesMissingLimits(t *testing.T) {
	for name, limits := range map[string]string{
		"no object": "", "null object": `,"rate_limits":null`, "empty object": `,"rate_limits":{}`,
		"null windows": `,"rate_limits":{"five_hour":null,"seven_day":null}`,
		"null fields":  `,"rate_limits":{"five_hour":{"used_percentage":null,"resets_at":null}}`,
		"gateway only": `,"rate_limits":{"spend_limit":{"used_percentage":62.8,"resets_at":1740787200}}`,
	} {
		r := mustParse(t, payload(limits, ""))
		if r.FiveHour != nil || r.SevenDay != nil {
			t.Errorf("%s: got figures from nowhere: %+v", name, r)
		}
	}

	only := fmt.Sprintf(`,"rate_limits":{"seven_day":{"used_percentage":0,"resets_at":%d}}`, in(time.Hour).Unix())
	r := mustParse(t, payload(only, ""))
	if r.FiveHour != nil || r.SevenDay == nil || r.SevenDay.Percent != 0 {
		t.Errorf("a lone weekly limit at 0%% was not read: %+v", r)
	}
}

func TestParsePayloadLeavesOutUnusableLimits(t *testing.T) {
	for name, limits := range map[string]string{
		"already reset":  rateLimits(50, in(-time.Second), 50, now),
		"far future":     rateLimits(50, in(9*time.Hour), 50, in(30*24*time.Hour)),
		"negative":       rateLimits(-1, in(time.Hour), -1, in(time.Hour)),
		"over a hundred": rateLimits(101, in(time.Hour), 5000, in(time.Hour)),
	} {
		if r := mustParse(t, payload(limits, "")); r.FiveHour != nil || r.SevenDay != nil {
			t.Errorf("%s: %+v, want nothing", name, r)
		}
	}
	if _, err := ParsePayload([]byte("not json"), now); err == nil {
		t.Error("broken payload gave no error")
	}
}

func TestMeasuredAtIsUnknownRatherThanGuessed(t *testing.T) {
	limits := rateLimits(1, in(time.Hour), 1, in(time.Hour))
	for name, cache := range map[string]string{
		"absent": "", "null": `,"prompt_cache":{"ttl":"5m","expires_at":null}`, "unknown lifetime": cacheUntil("2d", now),
	} {
		if r := mustParse(t, payload(limits, cache)); !r.MeasuredAt.IsZero() {
			t.Errorf("%s: measured at %v, want unknown", name, r.MeasuredAt)
		}
	}
	if r := mustParse(t, payload(limits, cacheUntil("5m", in(time.Hour)))); r.MeasuredAt.After(now) {
		t.Errorf("measured in the future: %v", r.MeasuredAt)
	}
}

func TestMergeKeepsTheNewestFigure(t *testing.T) {
	reset := in(2 * time.Hour)
	stored := Window{Percent: 40, ResetsAt: reset, AsOf: in(-10 * time.Minute)}
	unknown := time.Time{}

	cases := []struct {
		name       string
		percent    float64
		resetsAt   time.Time
		measuredAt time.Time
		want       Window
	}{
		{"newer reply", 42, reset, in(-time.Minute), Window{42, reset, in(-time.Minute), false}},
		{"newer reply, lower figure", 5, reset, in(-time.Minute), Window{5, reset, in(-time.Minute), false}},
		{"newer reply, account with an earlier reset", 5, in(time.Hour), in(-time.Minute), Window{5, in(time.Hour), in(-time.Minute), false}},
		{"idle session repeats an old figure", 20, reset, in(-time.Hour), stored},
		{"idle session repeats the same figure", 40, reset, in(-10 * time.Minute), stored},
		{"higher figure, older reply: time not overstated", 45, reset, in(-time.Hour), Window{45, reset, in(-10 * time.Minute), true}},
		{"no reply time, higher", 41, reset, unknown, Window{41, reset, now, true}},
		{"no reply time, same", 40, reset, unknown, stored},
		{"no reply time, lower", 39, reset, unknown, stored},
		{"no reply time, reset a second off", 39, reset.Add(time.Second), unknown, stored},
		{"newer reply, reset a second off", 42, reset.Add(time.Second), in(-time.Minute), Window{42, reset, in(-time.Minute), false}},
		{"no reply time, later window", 1, reset.Add(3 * time.Hour), unknown, Window{1, reset.Add(3 * time.Hour), now, true}},
		{"no reply time, earlier window", 90, reset.Add(-time.Hour), unknown, stored},
	}
	for _, c := range cases {
		old := stored
		got := Merge(Record{FiveHour: &old}, Reading{FiveHour: &Figure{c.percent, c.resetsAt}, MeasuredAt: c.measuredAt}, now)
		if !reflect.DeepEqual(*got.FiveHour, c.want) {
			t.Errorf("%s:\n got %+v\nwant %+v", c.name, *got.FiveHour, c.want)
		}
		if !reflect.DeepEqual(old, stored) {
			t.Errorf("%s: Merge changed its input", c.name)
		}
	}
}

func TestMergeReplacesAFigureWhoseWindowHasReset(t *testing.T) {
	old := &Window{Percent: 99, ResetsAt: in(-time.Minute), AsOf: in(-time.Minute)}
	got := Merge(Record{FiveHour: old}, Reading{FiveHour: &Figure{2, in(4 * time.Hour)}, MeasuredAt: in(-2 * time.Minute)}, now)
	if got.FiveHour.Percent != 2 {
		t.Errorf("percent = %v, want 2", got.FiveHour.Percent)
	}
}

func TestMergeKeepsALimitThatIsMissingThisTime(t *testing.T) {
	week := &Window{Percent: 10, ResetsAt: in(time.Hour), AsOf: now}
	if got := Merge(Record{SevenDay: week}, Reading{}, now); got.SevenDay != week {
		t.Errorf("weekly figure lost: %+v", got)
	}
}

func TestUpdateStoresOnlyFiguresAndTimesForThisUser(t *testing.T) {
	path := Path(t.TempDir(), "/Users/example/.claude")
	r := mustParse(t, payload(rateLimits(23.5, in(time.Hour), 41.2, in(50*time.Hour)), cacheUntil("5m", in(time.Minute))))
	if err := Update(path, r, now); err != nil {
		t.Fatal(err)
	}

	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, private := range []string{"secret-project", "abc123", "private name", "transcript", "example", "0.01"} {
		if strings.Contains(string(raw), private) {
			t.Errorf("stored file contains %q:\n%s", private, raw)
		}
	}
	for name, want := range map[string]os.FileMode{path: 0o600, filepath.Dir(path): 0o700} {
		info, err := os.Stat(name)
		if err != nil {
			t.Fatal(err)
		}
		if got := info.Mode().Perm(); got != want {
			t.Errorf("%s mode = %o, want %o", name, got, want)
		}
	}
	back, err := Load(path)
	if err != nil || back.FiveHour == nil || back.FiveHour.Percent != 23.5 || !back.FiveHour.AsOf.Equal(in(-4*time.Minute)) {
		t.Errorf("read back %+v, %v", back.FiveHour, err)
	}
}

func TestUpdateWithoutLimitsWritesNothing(t *testing.T) {
	path := Path(t.TempDir(), "/Users/example/.claude")
	if err := Update(path, Reading{}, now); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Error("a payload without limits created a file")
	}
}

func TestLoadMissingAndDamagedFiles(t *testing.T) {
	path := Path(t.TempDir(), "/Users/example/.claude")
	if r, err := Load(path); err != nil || r != (Record{}) {
		t.Errorf("missing file: %+v, %v", r, err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("{half"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(path); err == nil {
		t.Error("damaged file gave no error")
	}
	if err := Update(path, Reading{FiveHour: &Figure{7, in(time.Hour)}}, now); err != nil {
		t.Fatal(err)
	}
	if r, err := Load(path); err != nil || r.FiveHour.Percent != 7 {
		t.Errorf("damaged file was not replaced: %+v, %v", r, err)
	}
}

// Claude Code can stop a helper halfway through a write.
func TestUpdateClearsWhatAStoppedHelperLeft(t *testing.T) {
	path := Path(t.TempDir(), "/Users/example/.claude")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path+".tmp", []byte("{half a file, longer than what follows"+strings.Repeat(" ", 999)), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := Update(path, Reading{FiveHour: &Figure{7, in(time.Hour)}}, now); err != nil {
		t.Fatal(err)
	}
	if r, err := Load(path); err != nil || r.FiveHour == nil || r.FiveHour.Percent != 7 {
		t.Errorf("read back %+v, %v", r, err)
	}
	entries, err := os.ReadDir(filepath.Dir(path))
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if e.Name() != filepath.Base(path) && e.Name() != filepath.Base(path)+".lock" {
			t.Errorf("left behind: %s", e.Name())
		}
	}
}

func TestEachFolderHasItsOwnFile(t *testing.T) {
	state := t.TempDir()
	personal, work := Path(state, "/Users/example/.claude"), Path(state, "/Users/example/.claude-work")
	if personal == work {
		t.Fatal("two folders share one file")
	}
	if got := Path(state, "/Users/example/.claude/"); got != personal {
		t.Error("a trailing slash changes the file")
	}
	real, link := filepath.Join(state, "real"), filepath.Join(state, "link")
	if err := os.Mkdir(real, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	if Path(state, link) != Path(state, real) {
		t.Error("a link to a folder has another file than the folder")
	}
}

func TestSimultaneousUpdatesKeepTheHighestFigure(t *testing.T) {
	path := Path(t.TempDir(), "/Users/example/.claude")
	var wg sync.WaitGroup
	for i := 1; i <= 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := Update(path, Reading{FiveHour: &Figure{float64(i), in(time.Hour)}}, now); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	r, err := Load(path)
	if err != nil || r.FiveHour.Percent != 8 {
		t.Errorf("got %+v, %v; want 8%%", r.FiveHour, err)
	}
	left, _ := filepath.Glob(filepath.Join(filepath.Dir(path), "tmp-*"))
	if len(left) != 0 {
		t.Errorf("temporary files left behind: %v", left)
	}
}
