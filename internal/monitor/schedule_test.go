package monitor

import (
	"testing"
	"time"
)

func TestNextPoll(t *testing.T) {
	base := 5 * time.Minute
	at := time.Date(2026, 7, 28, 12, 0, 0, 0, time.UTC)

	cases := []struct {
		name   string
		resets []time.Time
		want   time.Duration
	}{
		{"no known resets", nil, base},
		{"resets far away", []time.Time{at.Add(3 * time.Hour), at.Add(24 * time.Hour)}, base},
		{"reset sooner than base wakes at the reset", []time.Time{at.Add(2 * time.Minute)}, 2*time.Minute + 2*time.Second},
		{"reset in seconds wakes just after it", []time.Time{at.Add(10 * time.Second)}, 12 * time.Second},
		{"reset just passed goes fast", []time.Time{at.Add(-time.Minute)}, FastPoll},
		{"stale reset far in the past does not stick fast", []time.Time{at.Add(-30 * time.Minute)}, base},
		{"passed reset wins over a far future one", []time.Time{at.Add(-time.Minute), at.Add(3 * time.Hour)}, FastPoll},
		{"zero times ignored", []time.Time{{}}, base},
	}
	for _, c := range cases {
		if got := NextPoll(base, c.resets, at); got != c.want {
			t.Errorf("%s: NextPoll = %v, want %v", c.name, got, c.want)
		}
	}
}
