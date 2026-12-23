// Command tokendump prints window token sums for a config dir — a
// diagnostic for the in-app token counts. Usage: go run ./tools/tokendump ~/.claude
package main

import (
	"fmt"
	"log"
	"os"
	"time"

	"use-ai/internal/tokencount"
)

func main() {
	if len(os.Args) < 2 {
		log.Fatal("usage: tokendump <configDir>")
	}
	configDir := os.Args[1]
	now := time.Now()
	weekStart := now.Add(-7 * 24 * time.Hour)

	s := tokencount.NewScanner()

	start := time.Now()
	s.Refresh(configDir, weekStart)
	coldScan := time.Since(start)

	start = time.Now()
	s.Refresh(configDir, weekStart)
	warmScan := time.Since(start)

	session := s.Sum(configDir, now.Add(-5*time.Hour), now)
	weekly := s.Sum(configDir, weekStart, now)

	fmt.Printf("cold scan: %v · warm rescan: %v\n", coldScan.Round(time.Millisecond), warmScan.Round(time.Millisecond))
	fmt.Printf("last 5h:  in=%d out=%d\n", session.All.In, session.All.Out)
	fmt.Printf("last 7d:  in=%d out=%d (by family: %v)\n", weekly.All.In, weekly.All.Out, weekly.ByFamily)
}
