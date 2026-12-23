// Package tokencount aggregates token usage from Claude Code's local
// transcript files (~/.claude*/projects/**/*.jsonl), bucketed by time so it
// can be summed over the subscription windows (5-hour session, 7-day weekly).
//
// The subscription usage endpoint reports only percentages; actual token
// counts exist solely in these transcripts. Counts include input, output,
// and both cache buckets — "tokens processed", matching what drains quota.
package tokencount

import (
	"bufio"
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const bucketMinutes = 5

// maxLineBytes matches large tool-result transcript lines.
const maxLineBytes = 10 * 1024 * 1024

type bucketKey = int64 // unix seconds floored to bucketMinutes

// Count is a token tally split by direction. In covers input plus both
// cache buckets (all input-side); Out is output tokens.
type Count struct {
	In  int64
	Out int64
}

func (c *Count) add(other Count) {
	c.In += other.In
	c.Out += other.Out
}

type bucket struct {
	All      Count
	ByFamily map[string]Count
}

type fileAgg struct {
	modTime time.Time
	size    int64
	buckets map[bucketKey]*bucket
}

// Scanner incrementally aggregates transcript files. Safe for concurrent use.
type Scanner struct {
	mu    sync.Mutex
	files map[string]*fileAgg
}

// NewScanner returns an empty scanner; the first Refresh does the full parse.
func NewScanner() *Scanner {
	return &Scanner{files: map[string]*fileAgg{}}
}

// Totals is the aggregate over a queried window.
type Totals struct {
	All      Count
	ByFamily map[string]Count
}

// Refresh re-parses transcripts under configDir that changed since the last
// call. Files last modified before oldest cannot contribute to any queried
// window and are skipped (append-only files: mtime bounds every timestamp).
func (s *Scanner) Refresh(configDir string, oldest time.Time) {
	root := filepath.Join(configDir, "projects")
	_ = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(d.Name(), ".jsonl") {
			return nil
		}
		info, err := d.Info()
		if err != nil || info.ModTime().Before(oldest) {
			return nil
		}

		s.mu.Lock()
		cached, ok := s.files[path]
		s.mu.Unlock()
		if ok && cached.modTime.Equal(info.ModTime()) && cached.size == info.Size() {
			return nil
		}

		agg := parseFile(path, info)
		if agg != nil {
			s.mu.Lock()
			s.files[path] = agg
			s.mu.Unlock()
		}
		return nil
	})
}

// Sum returns token totals for configDir's transcripts within [from, to).
func (s *Scanner) Sum(configDir string, from, to time.Time) Totals {
	prefix := filepath.Join(configDir, "projects") + string(filepath.Separator)
	fromKey := from.Unix() / (bucketMinutes * 60)
	toKey := to.Unix() / (bucketMinutes * 60)

	totals := Totals{ByFamily: map[string]Count{}}
	s.mu.Lock()
	defer s.mu.Unlock()
	for path, agg := range s.files {
		if !strings.HasPrefix(path, prefix) {
			continue
		}
		for key, b := range agg.buckets {
			if key < fromKey || key > toKey {
				continue
			}
			totals.All.add(b.All)
			for family, n := range b.ByFamily {
				sum := totals.ByFamily[family]
				sum.add(n)
				totals.ByFamily[family] = sum
			}
		}
	}
	return totals
}

type lineWire struct {
	Type      string `json:"type"`
	Timestamp string `json:"timestamp"`
	Message   struct {
		ID    string `json:"id"`
		Model string `json:"model"`
		Usage *struct {
			InputTokens              int64 `json:"input_tokens"`
			OutputTokens             int64 `json:"output_tokens"`
			CacheReadInputTokens     int64 `json:"cache_read_input_tokens"`
			CacheCreationInputTokens int64 `json:"cache_creation_input_tokens"`
		} `json:"usage"`
	} `json:"message"`
}

func parseFile(path string, info fs.FileInfo) *fileAgg {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()

	agg := &fileAgg{
		modTime: info.ModTime(),
		size:    info.Size(),
		buckets: map[bucketKey]*bucket{},
	}

	// Claude Code can write the same assistant message (same message id,
	// identical usage) on multiple lines; count each id once.
	seen := map[string]bool{}

	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 0, 1024*1024), maxLineBytes)
	for scanner.Scan() {
		var line lineWire
		if err := json.Unmarshal(scanner.Bytes(), &line); err != nil {
			continue
		}
		if line.Type != "assistant" || line.Message.Usage == nil {
			continue
		}
		if id := line.Message.ID; id != "" {
			if seen[id] {
				continue
			}
			seen[id] = true
		}
		ts, err := time.Parse(time.RFC3339, line.Timestamp)
		if err != nil {
			continue
		}

		u := line.Message.Usage
		count := Count{
			In:  u.InputTokens + u.CacheReadInputTokens + u.CacheCreationInputTokens,
			Out: u.OutputTokens,
		}
		key := ts.Unix() / (bucketMinutes * 60)
		b := agg.buckets[key]
		if b == nil {
			b = &bucket{ByFamily: map[string]Count{}}
			agg.buckets[key] = b
		}
		b.All.add(count)
		family := Family(line.Message.Model)
		sum := b.ByFamily[family]
		sum.add(count)
		b.ByFamily[family] = sum
	}
	return agg
}

// Family maps a model id to a coarse family name ("fable", "opus", ...).
func Family(model string) string {
	m := strings.ToLower(model)
	for _, family := range []string{"fable", "mythos", "opus", "sonnet", "haiku"} {
		if strings.Contains(m, family) {
			return family
		}
	}
	return "other"
}
