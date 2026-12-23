package main

import (
	"context"
	"sync"
	"time"

	wailsRuntime "github.com/wailsapp/wails/v2/pkg/runtime"

	"use-ai/internal/config"
	"use-ai/internal/statuspage"
)

// statusFeed describes one provider's status page.
type statusFeed struct {
	Provider string
	Label    string
	BaseURL  string
	// Components narrows the reported status to a subset. Empty means the
	// page-wide headline is used as-is.
	Components []string
}

// statusFeeds are the providers whose service health is displayed. The Codex
// feed is scoped: OpenAI's page covers 25 components (Sora, Ads API,
// FedRAMP…) whose health says nothing about whether Codex works.
var statusFeeds = []statusFeed{
	{Provider: config.ProviderClaude, Label: "Claude", BaseURL: "https://status.claude.com"},
	{
		Provider:   config.ProviderCodex,
		Label:      "Codex",
		BaseURL:    "https://status.openai.com",
		Components: []string{"Codex in ChatGPT Desktop", "Responses"},
	},
}

// IncidentDTO is an active incident as sent to the frontend.
type IncidentDTO struct {
	Name      string `json:"name"`
	Status    string `json:"status"`
	Body      string `json:"body"`
	UpdatedAt string `json:"updatedAt,omitempty"`
}

// ProviderStatusDTO is one provider's service-health line.
type ProviderStatusDTO struct {
	Provider    string       `json:"provider"`
	Label       string       `json:"label"`
	Description string       `json:"description"`
	Level       string       `json:"level"` // ok | warning | critical
	Incident    *IncidentDTO `json:"incident,omitempty"`
	Stale       bool         `json:"stale"`
	FetchedAt   string       `json:"fetchedAt,omitempty"`
}

// statusLoop polls the status pages on their own cadence, independent of the
// usage poll: these endpoints are unauthenticated and cheap, so they refresh
// far more often than the rate-limited usage API.
func (a *App) statusLoop() {
	a.refreshStatus()
	for {
		cfg := a.currentConfig()
		interval := time.Duration(cfg.Status.PollSeconds) * time.Second
		select {
		case <-a.stop:
			return
		case <-time.After(interval):
			if a.currentConfig().Status.Enabled {
				a.refreshStatus()
			}
		}
	}
}

func (a *App) refreshStatus() {
	results := make([]ProviderStatusDTO, len(statusFeeds))
	var wg sync.WaitGroup
	for i, feed := range statusFeeds {
		wg.Add(1)
		go func(i int, feed statusFeed) {
			defer wg.Done()
			results[i] = a.fetchStatus(feed)
		}(i, feed)
	}
	wg.Wait()

	a.mu.Lock()
	a.snapshot.Status = results
	snap := a.snapshot
	a.mu.Unlock()

	if a.ctx != nil {
		wailsRuntime.EventsEmit(a.ctx, "usage", snap)
	}
}

func (a *App) fetchStatus(feed statusFeed) ProviderStatusDTO {
	dto := ProviderStatusDTO{Provider: feed.Provider, Label: feed.Label}

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	status, err := a.status.Fetch(ctx, feed.BaseURL)
	if err != nil {
		return a.staleStatus(dto)
	}
	if len(feed.Components) > 0 {
		status = statuspage.Scoped(status, feed.Components)
	}

	dto.Description = status.Description
	dto.Level = statuspage.Level(status.Indicator)
	dto.FetchedAt = time.Now().Format(time.RFC3339)
	if status.Incident != nil {
		dto.Incident = &IncidentDTO{
			Name:   status.Incident.Name,
			Status: status.Incident.Status,
			Body:   status.Incident.Body,
		}
		if !status.Incident.UpdatedAt.IsZero() {
			dto.Incident.UpdatedAt = status.Incident.UpdatedAt.Format(time.RFC3339)
		}
	}

	a.mu.Lock()
	a.lastStatus[dto.Provider] = dto
	a.mu.Unlock()
	return dto
}

// staleStatus falls back to the last good line so a flaky network never blanks
// the status row.
func (a *App) staleStatus(dto ProviderStatusDTO) ProviderStatusDTO {
	a.mu.Lock()
	defer a.mu.Unlock()
	if last, ok := a.lastStatus[dto.Provider]; ok {
		last.Stale = true
		return last
	}
	dto.Description = "status unavailable"
	dto.Level = "warning"
	dto.Stale = true
	return dto
}
