package main

import (
	"os"
	"sort"
	"time"

	"use-ai/internal/config"
	"use-ai/internal/limits"
	"use-ai/internal/tokencount"
)

const (
	// claudeWatchInterval is how often the app looks whether the status line
	// helper has saved new limits. It only compares file times.
	claudeWatchInterval = 5 * time.Second

	// transcriptScanInterval is the least time between scans for new replies.
	transcriptScanInterval = time.Minute

	sessionLength = 5 * time.Hour
	weekLength    = 7 * 24 * time.Hour
	sparkDays     = 7

	noClaudeNumbers = "No numbers yet. Set up the status line helper (see the README), then send a message in Claude Code."
)

// refreshClaude rebuilds the Claude cards from what the helper saved.
func (a *App) refreshClaude() {
	a.claudeMu.Lock()
	now := time.Now()
	for _, acct := range a.currentConfig().Accounts {
		a.setCard(a.claudeCard(acct, now))
	}
	a.claudeMu.Unlock()
	a.publish()
}

func (a *App) claudeCard(acct config.Account, now time.Time) AccountDTO {
	dto := AccountDTO{ID: acct.ID(), Provider: acct.Provider, Label: acct.Label}
	dto.Spark = a.dailySpark(acct.ConfigDir, now)

	record, err := loadLimits(acct.ConfigDir)
	if err != nil {
		dto.Error = "the saved limits cannot be read; the next Claude Code reply replaces them"
		return dto
	}
	dto.OK = true
	if record.FiveHour == nil && record.SevenDay == nil {
		dto.Notice = noClaudeNumbers
		return dto
	}
	if w := record.FiveHour; w != nil {
		dto.Session = claudeWindow(w, now)
		if !dto.Session.Ended {
			session := a.tokens.Sum(acct.ConfigDir, w.ResetsAt.Add(-sessionLength), now)
			dto.Session.TokensIn, dto.Session.TokensOut = session.All.In, session.All.Out
		}
	}
	if w := record.SevenDay; w != nil {
		dto.Weekly = claudeWindow(w, now)
		if !dto.Weekly.Ended {
			weekly := a.tokens.Sum(acct.ConfigDir, w.ResetsAt.Add(-weekLength), now)
			dto.Weekly.TokensIn, dto.Weekly.TokensOut = weekly.All.In, weekly.All.Out
			dto.WeeklyMix = mixFrom(weekly.ByFamily)
		}
	}
	return dto
}

func claudeWindow(w *limits.Window, now time.Time) *WindowDTO {
	dto := windowDTO(w.Percent, w.ResetsAt, w.AsOf, now)
	dto.AsOfEstimated = w.Estimated
	return dto
}

func limitsPath(configDir string) (string, error) {
	stateDir, err := config.Dir()
	if err != nil {
		return "", err
	}
	return limits.Path(stateDir, configDir), nil
}

func loadLimits(configDir string) (limits.Record, error) {
	path, err := limitsPath(configDir)
	if err != nil {
		return limits.Record{}, err
	}
	return limits.Load(path)
}

// watchClaudeLoop shows new limits soon after a reply, instead of at the next
// full refresh. The token counts beside them follow within a minute.
func (a *App) watchClaudeLoop() {
	seen := a.claudeFileTimes()
	scan := scanPlan{last: time.Now()} // refreshLoop scans at the start
	ticker := time.NewTicker(claudeWatchInterval)
	defer ticker.Stop()
	for {
		select {
		case <-a.stop:
			return
		case <-ticker.C:
			latest := a.claudeFileTimes()
			changed := latest != seen
			seen = latest
			scanNow := scan.due(changed, time.Now())
			if scanNow {
				a.scanTranscripts()
			}
			if changed || scanNow {
				a.refreshClaude()
			}
		}
	}
}

// scanPlan spaces out transcript scans, which walk every session file.
type scanPlan struct {
	last    time.Time
	waiting bool // limits changed since the last scan
}

func (p *scanPlan) due(changed bool, now time.Time) bool {
	p.waiting = p.waiting || changed
	if !p.waiting || now.Sub(p.last) < transcriptScanInterval {
		return false
	}
	p.last, p.waiting = now, false
	return true
}

// claudeFileTimes sums up when the saved limits last changed.
func (a *App) claudeFileTimes() string {
	var times string
	for _, acct := range a.currentConfig().Accounts {
		path, err := limitsPath(acct.ConfigDir)
		if err != nil {
			continue
		}
		if info, err := os.Stat(path); err == nil {
			times += info.ModTime().Format(time.RFC3339Nano)
		}
		times += "|"
	}
	return times
}

// scanTranscripts reads the token counts from Claude Code's local transcripts.
// The first scan of a large folder takes seconds.
func (a *App) scanTranscripts() {
	oldest := time.Now().Add(-weekLength)
	for _, acct := range a.currentConfig().Accounts {
		a.tokens.Refresh(acct.ConfigDir, oldest)
	}
}

// dailySpark returns total tokens per local calendar day, oldest first,
// covering the last 7 days including today.
func (a *App) dailySpark(configDir string, now time.Time) []int64 {
	local := now.Local()
	today := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, time.Local)

	spark := make([]int64, 0, sparkDays)
	for i := sparkDays - 1; i >= 0; i-- {
		start := today.AddDate(0, 0, -i)
		totals := a.tokens.Sum(configDir, start, start.AddDate(0, 0, 1))
		spark = append(spark, totals.All.In+totals.All.Out)
	}
	return spark
}

// mixFrom sorts family totals (in+out) descending, dropping empty families.
func mixFrom(byFamily map[string]tokencount.Count) []MixEntry {
	var mix []MixEntry
	for family, count := range byFamily {
		if total := count.In + count.Out; total > 0 {
			mix = append(mix, MixEntry{Family: family, Tokens: total})
		}
	}
	sort.Slice(mix, func(i, j int) bool { return mix[i].Tokens > mix[j].Tokens })
	return mix
}
