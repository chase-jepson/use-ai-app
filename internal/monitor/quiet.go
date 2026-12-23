package monitor

import "time"

// InQuietHours reports whether now falls inside the [start, end) daily
// window. The window may wrap past midnight ("23:00"–"08:00"). Invalid or
// equal times report false (never silently suppress alerts on bad config).
func InQuietHours(start, end string, now time.Time) bool {
	s, errS := time.Parse("15:04", start)
	e, errE := time.Parse("15:04", end)
	if errS != nil || errE != nil {
		return false
	}

	startMin := s.Hour()*60 + s.Minute()
	endMin := e.Hour()*60 + e.Minute()
	nowMin := now.Hour()*60 + now.Minute()

	if startMin == endMin {
		return false
	}
	if startMin < endMin {
		return nowMin >= startMin && nowMin < endMin
	}
	// Wraps past midnight.
	return nowMin >= startMin || nowMin < endMin
}
