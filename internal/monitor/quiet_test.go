package monitor

import (
	"testing"
	"time"
)

func at(h, m int) time.Time {
	return time.Date(2026, 7, 28, h, m, 0, 0, time.Local)
}

func TestInQuietHours(t *testing.T) {
	cases := []struct {
		name       string
		start, end string
		now        time.Time
		want       bool
	}{
		{"same-day inside", "13:00", "15:00", at(14, 0), true},
		{"same-day before", "13:00", "15:00", at(12, 59), false},
		{"same-day at start", "13:00", "15:00", at(13, 0), true},
		{"same-day at end is outside", "13:00", "15:00", at(15, 0), false},
		{"wraparound late night", "23:00", "08:00", at(23, 30), true},
		{"wraparound early morning", "23:00", "08:00", at(3, 0), true},
		{"wraparound just before end", "23:00", "08:00", at(7, 59), true},
		{"wraparound at end is outside", "23:00", "08:00", at(8, 0), false},
		{"wraparound midday outside", "23:00", "08:00", at(12, 0), false},
		{"equal times never quiet", "08:00", "08:00", at(8, 0), false},
		{"invalid start never quiet", "25:99", "08:00", at(3, 0), false},
		{"invalid end never quiet", "23:00", "", at(3, 0), false},
	}
	for _, c := range cases {
		if got := InQuietHours(c.start, c.end, c.now); got != c.want {
			t.Errorf("%s: InQuietHours(%q, %q, %v) = %v, want %v", c.name, c.start, c.end, c.now, got, c.want)
		}
	}
}
