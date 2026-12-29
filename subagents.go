package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const (
	subagentIdleTTLSec   = 3
	subagentActiveTTLSec = 2
)

type subagentCache struct {
	TS      int64 `json:"ts"`
	SaCount int   `json:"sc"`
	Count   int   `json:"c"`
}

// queryActiveDescendantSubagents handles depth-2+ /boost and /swarm workers
// when the top-level stdin payload reports 0 running direct subagents.
// Only runs when <brain>/<cid>/.system_generated/subagents exists on disk, and
// caches results briefly per session (invalidated immediately when new subagent
// manifests appear or when forceFresh is set on active->idle transitions) to
// avoid spawning sqlite3 on every 300 ms streaming tick.
func queryActiveDescendantSubagents(cid, home, stDir string, now int64, forceFresh bool) int {
	cidClean := sanitizeID(cid)
	if cidClean == "" || home == "" {
		return 0
	}
	saDir := filepath.Join(home, ".gemini", "antigravity-cli", "brain", cidClean, ".system_generated", "subagents")
	entries, err := os.ReadDir(saDir)
	if err != nil {
		return 0
	}
	saCount := len(entries)

	var cachePath string
	var cache subagentCache
	if stDir != "" {
		cachePath = filepath.Join(stDir, cidClean+".sub.json")
		if b, err := os.ReadFile(cachePath); err == nil {
			_ = json.Unmarshal(b, &cache)
		}
		if !forceFresh && cache.TS > 0 && cache.SaCount == saCount && now >= cache.TS {
			ttl := int64(subagentIdleTTLSec)
			if cache.Count > 0 {
				ttl = subagentActiveTTLSec
			}
			if now-cache.TS < ttl {
				return cache.Count
			}
		}
	}

	dbPath := filepath.Join(home, ".gemini", "antigravity-cli", "conversation_summaries.db")
	if fi, err := os.Stat(dbPath); err != nil || fi.IsDir() {
		return 0
	}

	query := fmt.Sprintf(
		"WITH RECURSIVE desc(id) AS (SELECT '%s' UNION SELECT cs.conversation_id FROM conversation_summaries cs JOIN desc d ON cs.parent_conversation_id = d.id OR cs.spawner_conversation_id = d.id) SELECT count(*) FROM conversation_summaries WHERE conversation_id IN (SELECT id FROM desc) AND conversation_id != '%s' AND killed = 0 AND status IN ('CASCADE_RUN_STATUS_RUNNING', 'CASCADE_RUN_STATUS_BUSY', 'CASCADE_RUN_STATUS_CANCELING');",
		cidClean, cidClean,
	)

	out, err := runCmdBounded(
		250*time.Millisecond,
		nil,
		nil,
		"sqlite3", "-readonly", "-cmd", ".timeout 50", dbPath, query,
	)
	if err != nil {
		// On transient SQLite timeout, keep cached count if recent and avoid immediate retry storm.
		if cachePath != "" {
			cache.TS = now
			cache.SaCount = saCount
			writeCacheAtomic(cachePath, &cache)
		}
		return cache.Count
	}
	line := strings.TrimSpace(strings.SplitN(strings.ReplaceAll(string(out), "\r", ""), "\n", 2)[0])
	n, err := strconv.Atoi(line)
	if err != nil || n < 0 {
		n = 0
	}
	if cachePath != "" {
		cache = subagentCache{TS: now, SaCount: saCount, Count: n}
		writeCacheAtomic(cachePath, &cache)
	}
	return n
}
