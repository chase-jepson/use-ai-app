package monitor

import "time"

const (
	// FastPoll is the cadence right after a window reset, until fresh data
	// confirms the rollover.
	FastPoll = 30 * time.Second

	// rolloverGrace bounds fast mode: if the server keeps reporting a
	// resets_at older than this, stop assuming a rollover is imminent.
	rolloverGrace = 10 * time.Minute

	// wakeSlack lands the timed wake just after the reset, not just before.
	wakeSlack = 2 * time.Second
)

// NextPoll picks the delay until the next fetch. Normally base; if the
// nearest known reset lands before then, wake right at that reset; once a
// reset has just passed (data still shows the old window), poll fast until
// the rollover is observed.
func NextPoll(base time.Duration, resets []time.Time, now time.Time) time.Duration {
	var nearest time.Time
	rollingOver := false

	for _, reset := range resets {
		if reset.IsZero() {
			continue
		}
		if reset.Before(now) {
			if now.Sub(reset) < rolloverGrace {
				rollingOver = true
			}
			continue
		}
		if nearest.IsZero() || reset.Before(nearest) {
			nearest = reset
		}
	}

	if rollingOver {
		return FastPoll
	}
	if !nearest.IsZero() {
		if until := nearest.Sub(now) + wakeSlack; until < base {
			if until < wakeSlack {
				return wakeSlack
			}
			return until
		}
	}
	return base
}
