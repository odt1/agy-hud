package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"
)

const (
	dejaTTLSec     = 15
	dejaBackoffSec = 30
	dejaCmdTimeout = 600 * time.Millisecond
)

type dejaCache struct {
	TS           int64  `json:"ts"`
	BackoffUntil int64  `json:"backoff_until,omitempty"`
	Raw          string `json:"raw"`
}

var (
	reDejaEarlier  = regexp.MustCompile(`^([0-9]+)\s+earlier([:\s]|$)`)
	reDejaQuietWk  = regexp.MustCompile(`quiet\s+today.*·\s*([0-9]+)\s+agent\s+recall[^,]*,\s*([0-9.]+\s*[KMG]?B)`)
	reDejaTodayRec = regexp.MustCompile(`([0-9]+)\s+recall.*·\s*([0-9.]+\s*[KMG]?B)\s+injected`)
	reDejaInjected = regexp.MustCompile(`([0-9.]+\s*[KMG]?B)\s+injected`)
)

func findDejaBin(home string) string {
	if runtime.GOOS == "windows" && home != "" {
		p := filepath.Join(home, "AppData", "Local", "Microsoft", "WinGet", "Links", "deja.exe")
		if fi, err := os.Stat(p); err == nil && !fi.IsDir() {
			return p
		}
	}
	if p, err := exec.LookPath("deja"); err == nil {
		return p
	}
	return ""
}

func readSharedDejaBackoff(stDir string) int64 {
	b, err := os.ReadFile(filepath.Join(stDir, "deja.backoff"))
	if err != nil {
		return 0
	}
	n, _ := strconv.ParseInt(strings.TrimSpace(string(b)), 10, 64)
	return n
}

func getDejaShort(sid string, rawPayload []byte, stDir, home string, now int64) string {
	dejaBin := findDejaBin(home)
	if dejaBin == "" {
		return ""
	}

	dkey := sanitizeID(sid)
	if dkey == "" {
		dkey = "default"
	}
	cachePath := filepath.Join(stDir, dkey+".deja.json")
	legacyPath := filepath.Join(stDir, dkey+".deja")

	var cache dejaCache
	if b, err := os.ReadFile(cachePath); err == nil {
		_ = json.Unmarshal(b, &cache)
	} else if b, err := os.ReadFile(legacyPath); err == nil {
		// Seed from legacy bash cache if present.
		lines := strings.Split(strings.ReplaceAll(string(b), "\r", ""), "\n")
		if len(lines) >= 2 {
			cache.TS, _ = strconv.ParseInt(strings.TrimSpace(lines[0]), 10, 64)
			cache.Raw = strings.TrimSpace(lines[1])
		}
	}

	sharedBackoff := readSharedDejaBackoff(stDir)
	needFetch := (now-cache.TS >= dejaTTLSec || now < cache.TS) && now >= cache.BackoffUntil && now >= sharedBackoff
	if needFetch {
		var extraEnv []string
		if os.Getenv("DEJA_CONFIG_FILE") == "" && home != "" {
			cfgPath := filepath.Join(home, ".gemini", "config", "deja", "config.toml")
			if fi, err := os.Stat(cfgPath); err == nil && !fi.IsDir() {
				extraEnv = []string{"DEJA_CONFIG_FILE=" + cfgPath}
			}
		}
		out, err := runCmdBounded(
			dejaCmdTimeout,
			rawPayload,
			extraEnv,
			dejaBin, "statusline",
		)
		if err == nil {
			line := strings.TrimSpace(strings.SplitN(strings.ReplaceAll(string(out), "\r", ""), "\n", 2)[0])
			cache.TS = now
			cache.BackoffUntil = 0
			cache.Raw = line
			writeCacheAtomic(cachePath, &cache)
		} else {
			// On timeout/lock contention, keep the last good text and write both per-session
			// and shared cross-tab backoff so concurrent tabs don't stampede deja's index.
			until := now + dejaBackoffSec
			cache.BackoffUntil = until
			writeCacheAtomic(cachePath, &cache)
			writeFileAtomic(filepath.Join(stDir, "deja.backoff"), []byte(strconv.FormatInt(until, 10)+"\n"))
		}
	}

	return formatDejaRaw(cache.Raw)
}

func formatDejaRaw(raw string) string {
	if raw == "" {
		return ""
	}
	// File-in-hand format: "deja · <file> · <N> earlier: ..."
	if strings.HasPrefix(raw, "deja · ") {
		rest := strings.TrimPrefix(raw, "deja · ")
		if idx := strings.Index(rest, " · "); idx != -1 {
			file := strings.TrimSpace(rest[:idx])
			tail := rest[idx+len(" · "):]
			if file != "" {
				if m := reDejaEarlier.FindStringSubmatch(tail); m != nil {
					return cutRunes(file, 14) + " · " + m[1] + " earlier"
				}
			}
		}
	}

	if strings.Contains(raw, "indexing") || strings.Contains(raw, "rebuilding") {
		return "indexing"
	}
	if strings.Contains(raw, "off here") || strings.Contains(raw, "cannot answer") {
		return "off"
	}
	if m := reDejaQuietWk.FindStringSubmatch(raw); m != nil {
		return m[1] + "r/wk · " + strings.ReplaceAll(m[2], " ", "")
	}
	if m := reDejaTodayRec.FindStringSubmatch(raw); m != nil {
		return m[1] + "r · " + strings.ReplaceAll(m[2], " ", "")
	}
	if m := reDejaInjected.FindStringSubmatch(raw); m != nil {
		if strings.TrimSpace(m[1]) != "0 B" {
			return strings.ReplaceAll(m[1], " ", "")
		}
	}
	return ""
}
