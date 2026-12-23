package statuspage

import (
	"bytes"
	"context"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func fixture(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestParseSummaryReadsStatusAndComponents(t *testing.T) {
	s, err := parseSummary(fixture(t, "anthropic-summary.json"))
	if err != nil {
		t.Fatal(err)
	}
	if s.Description != "All Systems Operational" {
		t.Fatalf("description = %q", s.Description)
	}
	if s.Indicator != "none" {
		t.Fatalf("indicator = %q", s.Indicator)
	}
	if got := s.Components["Claude Code"]; got != "operational" {
		t.Fatalf("Claude Code = %q", got)
	}
}

// OpenAI's summary.json has no "incidents" key at all. Parsing must not fail.
func TestParseSummaryToleratesMissingIncidentsKey(t *testing.T) {
	s, err := parseSummary(fixture(t, "openai-summary.json"))
	if err != nil {
		t.Fatalf("openai summary failed to parse: %v", err)
	}
	if got := s.Components["Responses"]; got != "degraded_performance" {
		t.Fatalf("Responses = %q", got)
	}
}

func TestActiveIncidentSkipsResolved(t *testing.T) {
	inc, err := activeIncident(fixture(t, "openai-incidents.json"))
	if err != nil {
		t.Fatal(err)
	}
	if inc == nil {
		t.Fatal("expected the unresolved incident, got nil")
	}
	if inc.Name != "Elevated errors on Responses" {
		t.Fatalf("picked the wrong incident: %q", inc.Name)
	}
	if inc.Body != "We are continuing to investigate this issue." {
		t.Fatalf("expected the NEWEST update body, got %q", inc.Body)
	}
	if inc.Status != "investigating" {
		t.Fatalf("status = %q", inc.Status)
	}
}

// The 404 body is HTML. Decoding must return an error, never panic.
func TestParseSummaryRejectsHTMLBody(t *testing.T) {
	if _, err := parseSummary(fixture(t, "openai-404.html")); err == nil {
		t.Fatal("HTML body parsed as JSON without error")
	}
}

func TestLevelMapsIndicator(t *testing.T) {
	cases := map[string]string{
		"none": "ok", "minor": "warning", "major": "critical",
		"critical": "critical", "": "ok", "bogus": "warning",
	}
	for indicator, want := range cases {
		if got := Level(indicator); got != want {
			t.Errorf("Level(%q) = %q, want %q", indicator, got, want)
		}
	}
}

// The Codex line must report a degraded Codex-relevant component even when
// the page-wide headline still says everything is fine.
func TestScopedPrefersDegradedNamedComponent(t *testing.T) {
	s, err := parseSummary(fixture(t, "openai-summary.json"))
	if err != nil {
		t.Fatal(err)
	}
	scoped := Scoped(s, []string{"Codex in ChatGPT Desktop", "Responses"})
	if scoped.Description == "All Systems Operational" {
		t.Fatal("scoped description ignored the degraded Responses component")
	}
	if scoped.Indicator == "none" {
		t.Fatal("scoped indicator stayed none despite a degraded component")
	}
}

func TestScopedFallsBackToHeadlineWhenComponentsHealthy(t *testing.T) {
	s, err := parseSummary(fixture(t, "anthropic-summary.json"))
	if err != nil {
		t.Fatal(err)
	}
	scoped := Scoped(s, []string{"Claude Code"})
	if scoped.Description != "All Systems Operational" {
		t.Fatalf("description = %q, want the page headline", scoped.Description)
	}
}

// When every named component is absent from the page (e.g. the provider
// renamed it), Scoped falls back to the raw headline just like the healthy
// case above — but that fallback is silent unless it logs, defeating the
// whole point of scoping. This pins the log line as the only observable
// signal of that failure mode.
func TestScopedLogsWhenNoNamedComponentsMatchThePage(t *testing.T) {
	s, err := parseSummary(fixture(t, "anthropic-summary.json"))
	if err != nil {
		t.Fatal(err)
	}

	var buf bytes.Buffer
	orig := log.Writer()
	log.SetOutput(&buf)
	defer log.SetOutput(orig)

	scoped := Scoped(s, []string{"Component That Does Not Exist"})

	if scoped.Description != s.Description {
		t.Fatalf("description = %q, want the untouched page headline %q", scoped.Description, s.Description)
	}
	if !strings.Contains(buf.String(), "Component That Does Not Exist") {
		t.Fatalf("expected a log naming the unmatched component, got %q", buf.String())
	}
}

// A single matched component (even a healthy one) is enough evidence that
// scoping is still working, so it must not log.
func TestScopedDoesNotLogWhenAtLeastOneComponentMatches(t *testing.T) {
	s, err := parseSummary(fixture(t, "anthropic-summary.json"))
	if err != nil {
		t.Fatal(err)
	}

	var buf bytes.Buffer
	orig := log.Writer()
	log.SetOutput(&buf)
	defer log.SetOutput(orig)

	Scoped(s, []string{"Claude Code", "Component That Does Not Exist"})

	if buf.Len() != 0 {
		t.Fatalf("expected no log when at least one named component matched, got %q", buf.String())
	}
}

func TestFetchReturnsStatusAndIncident(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v2/summary.json":
			w.Write(fixture(t, "openai-summary.json"))
		case "/api/v2/incidents.json":
			w.Write(fixture(t, "openai-incidents.json"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	got, err := NewClient().Fetch(context.Background(), srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	if got.Incident == nil || got.Incident.Name != "Elevated errors on Responses" {
		t.Fatalf("incident = %+v", got.Incident)
	}
}

// A provider whose incidents endpoint is broken must still yield a headline.
func TestFetchSurvivesBrokenIncidentsEndpoint(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v2/summary.json" {
			w.Header().Set("Content-Type", "application/json")
			w.Write(fixture(t, "anthropic-summary.json"))
			return
		}
		w.Header().Set("Content-Type", "text/html")
		w.WriteHeader(http.StatusNotFound)
		w.Write(fixture(t, "openai-404.html"))
	}))
	defer srv.Close()

	got, err := NewClient().Fetch(context.Background(), srv.URL)
	if err != nil {
		t.Fatalf("a broken incidents endpoint must not fail the whole fetch: %v", err)
	}
	if got.Description != "All Systems Operational" {
		t.Fatalf("description = %q", got.Description)
	}
	if got.Incident != nil {
		t.Fatalf("incident should be nil when the endpoint is broken, got %+v", got.Incident)
	}
}
