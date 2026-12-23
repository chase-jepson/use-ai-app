// Package statuspage reads Atlassian Statuspage v2 feeds.
//
// Two providers are consumed and they are NOT equivalent:
// status.claude.com is real Statuspage (summary.json carries incidents);
// status.openai.com is a Statuspage-compatible shim on Next.js whose
// summary.json has no incidents key and whose incidents/unresolved.json
// 404s with an HTML body. Both are therefore served by one path: summary.json
// for the headline, incidents.json filtered to unresolved for detail.
package statuspage

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"sort"
	"time"
)

const (
	summaryPath   = "/api/v2/summary.json"
	incidentsPath = "/api/v2/incidents.json"
	maxBody       = 1 << 20 // 1 MiB: OpenAI's summary lists 25 components
)

// Incident is the active (unresolved) incident and its newest update.
type Incident struct {
	Name      string
	Status    string // investigating | identified | monitoring
	Body      string
	UpdatedAt time.Time
}

// Status is one provider's service health.
type Status struct {
	Description string
	Indicator   string // none | minor | major | critical
	Components  map[string]string
	Incident    *Incident
}

type summaryWire struct {
	Status struct {
		Indicator   string `json:"indicator"`
		Description string `json:"description"`
	} `json:"status"`
	Components []struct {
		Name   string `json:"name"`
		Status string `json:"status"`
	} `json:"components"`
}

type incidentsWire struct {
	Incidents []struct {
		Name       string  `json:"name"`
		Status     string  `json:"status"`
		ResolvedAt *string `json:"resolved_at"`
		Updates    []struct {
			Status    string    `json:"status"`
			Body      string    `json:"body"`
			DisplayAt time.Time `json:"display_at"`
		} `json:"incident_updates"`
	} `json:"incidents"`
}

func parseSummary(raw []byte) (Status, error) {
	var wire summaryWire
	if err := json.Unmarshal(raw, &wire); err != nil {
		return Status{}, fmt.Errorf("decode summary: %w", err)
	}
	components := make(map[string]string, len(wire.Components))
	for _, c := range wire.Components {
		components[c.Name] = c.Status
	}
	return Status{
		Description: wire.Status.Description,
		Indicator:   wire.Status.Indicator,
		Components:  components,
	}, nil
}

// activeIncident returns the first unresolved incident with its newest
// update. incidents.json includes resolved incidents, so filtering is not
// optional.
func activeIncident(raw []byte) (*Incident, error) {
	var wire incidentsWire
	if err := json.Unmarshal(raw, &wire); err != nil {
		return nil, fmt.Errorf("decode incidents: %w", err)
	}
	for _, inc := range wire.Incidents {
		if inc.ResolvedAt != nil && *inc.ResolvedAt != "" {
			continue
		}
		if inc.Status == "resolved" || inc.Status == "postmortem" {
			continue
		}
		updates := append([]struct {
			Status    string    `json:"status"`
			Body      string    `json:"body"`
			DisplayAt time.Time `json:"display_at"`
		}(nil), inc.Updates...)
		sort.Slice(updates, func(i, j int) bool {
			return updates[i].DisplayAt.After(updates[j].DisplayAt)
		})

		out := &Incident{Name: inc.Name, Status: inc.Status}
		if len(updates) > 0 {
			out.Body = updates[0].Body
			out.UpdatedAt = updates[0].DisplayAt
			if out.Status == "" {
				out.Status = updates[0].Status
			}
		}
		return out, nil
	}
	return nil, nil
}

// Level maps a Statuspage indicator to a UI severity. Unknown indicators are
// treated as warning rather than ok: an unrecognised value is more likely a
// new problem state than a new healthy one.
func Level(indicator string) string {
	switch indicator {
	case "none", "":
		return "ok"
	case "minor":
		return "warning"
	case "major", "critical":
		return "critical"
	default:
		return "warning"
	}
}

// componentSeverity ranks a component status for "worst wins" selection.
func componentSeverity(status string) int {
	switch status {
	case "operational":
		return 0
	case "under_maintenance":
		return 1
	case "degraded_performance":
		return 2
	case "partial_outage":
		return 3
	case "major_outage":
		return 4
	default:
		return 1
	}
}

func componentIndicator(status string) string {
	switch componentSeverity(status) {
	case 0:
		return "none"
	case 3, 4:
		return "critical"
	default:
		return "minor"
	}
}

func humanComponentStatus(status string) string {
	switch status {
	case "degraded_performance":
		return "Degraded performance"
	case "partial_outage":
		return "Partial outage"
	case "major_outage":
		return "Major outage"
	case "under_maintenance":
		return "Under maintenance"
	default:
		return status
	}
}

// Scoped narrows a page-wide status to a named subset of components. When any
// named component is unhealthy, its status becomes the reported description —
// deliberately overriding a page headline that still reads "All Systems
// Operational" because 20+ unrelated components are fine. When all named
// components are healthy, the page headline is used unchanged.
//
// If none of names is present in s.Components at all — e.g. a provider
// renamed or removed a tracked component — the caller silently falls back to
// the raw page headline with no signal that scoping stopped working. That
// case is logged so it doesn't go unnoticed.
func Scoped(s Status, names []string) Status {
	worst, worstName := 0, ""
	matched := false
	for _, name := range names {
		status, ok := s.Components[name]
		if !ok {
			continue
		}
		matched = true
		if sev := componentSeverity(status); sev > worst {
			worst, worstName = sev, name
		}
	}
	if len(names) > 0 && !matched {
		log.Printf("statuspage: none of the tracked components %v were found on the status page", names)
	}
	if worstName == "" {
		return s
	}
	scoped := s
	scoped.Description = fmt.Sprintf("%s — %s",
		humanComponentStatus(s.Components[worstName]), worstName)
	scoped.Indicator = componentIndicator(s.Components[worstName])
	return scoped
}

// Client fetches provider status.
type Client struct {
	HTTPClient *http.Client
}

// NewClient returns a client with a short timeout: status is decorative and
// must never delay or block the usage poll.
func NewClient() *Client {
	return &Client{HTTPClient: &http.Client{Timeout: 10 * time.Second}}
}

func (c *Client) get(ctx context.Context, url string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "use-ai/0.2.0")

	resp, err := c.HTTPClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("status endpoint returned %d", resp.StatusCode)
	}
	return io.ReadAll(io.LimitReader(resp.Body, maxBody))
}

// Fetch reads one provider's status. A failing incidents endpoint degrades to
// "no incident" rather than failing the whole call, because OpenAI's incident
// routes are unreliable while its summary is not.
func (c *Client) Fetch(ctx context.Context, baseURL string) (Status, error) {
	raw, err := c.get(ctx, baseURL+summaryPath)
	if err != nil {
		return Status{}, err
	}
	status, err := parseSummary(raw)
	if err != nil {
		return Status{}, err
	}

	if rawIncidents, err := c.get(ctx, baseURL+incidentsPath); err == nil {
		if incident, err := activeIncident(rawIncidents); err == nil {
			status.Incident = incident
		}
	}
	return status, nil
}
