package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// queryActiveDescendantSubagents handles depth-2+ /boost and /swarm workers
// when the top-level stdin payload reports 0 running direct subagents.
// Only runs when <brain>/<cid>/.system_generated/subagents exists on disk.
func queryActiveDescendantSubagents(cid, home string) int {
	cidClean := sanitizeID(cid)
	if cidClean == "" || home == "" {
		return 0
	}
	saDir := filepath.Join(home, ".gemini", "antigravity-cli", "brain", cidClean, ".system_generated", "subagents")
	if fi, err := os.Stat(saDir); err != nil || !fi.IsDir() {
		return 0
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
		return 0
	}
	line := strings.TrimSpace(strings.SplitN(strings.ReplaceAll(string(out), "\r", ""), "\n", 2)[0])
	n, err := strconv.Atoi(line)
	if err != nil || n < 0 {
		return 0
	}
	return n
}
