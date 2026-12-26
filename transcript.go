package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

const tokCacheSchemaVersion = 2

type TranscriptStats struct {
	OK        bool
	TotIn     int64
	TotCW     int64
	TotCR     int64
	TotOut    int64
	FirstTS   int64
	LastTS    int64
	LastHitTS int64
	LastIn    int64
	LastCW    int64
	LastCR    int64
	CacheObs  bool
	LastModel string
}

type tokFileState struct {
	Offset int64    `json:"o"`
	StepID string   `json:"i,omitempty"`
	Usage  [4]int64 `json:"u,omitempty"`
	IsMain bool     `json:"m,omitempty"`
}

type tokCache struct {
	Version   int                     `json:"v,omitempty"`
	Sig       string                  `json:"sig"`
	Tot       [4]int64                `json:"tot"`
	FirstTS   int64                   `json:"fts"`
	LastTS    int64                   `json:"lts"`
	LastHitTS int64                   `json:"lhts,omitempty"`
	LastIn    int64                   `json:"lin"`
	LastCW    int64                   `json:"lcw"`
	LastCR    int64                   `json:"lcr"`
	CacheObs  bool                    `json:"cobs"`
	LastModel string                  `json:"lmod,omitempty"`
	Files     map[string]tokFileState `json:"files"`
}

type transcriptLine struct {
	Type                    string          `json:"type"`
	CreatedAt               string          `json:"created_at"`
	Model                   string          `json:"model"`
	StepIndex               json.RawMessage `json:"step_index"`
	InputTokens             *int64          `json:"input_tokens"`
	OutputTokens            *int64          `json:"output_tokens"`
	CacheCreationTokens     *int64          `json:"cache_creation_tokens"`
	CacheCreationInputToks  *int64          `json:"cache_creation_input_tokens"`
	CacheReadTokens         *int64          `json:"cache_read_tokens"`
	CacheReadInputTokens    *int64          `json:"cache_read_input_tokens"`
}

func resolveTranscriptPath(tp, sid, home string) string {
	norm := strings.ReplaceAll(tp, "\\", "/")
	if norm != "" {
		if fi, err := os.Stat(norm); err == nil && !fi.IsDir() {
			return norm
		}
		// Work around antigravity-cli#744 (/.gemini/antigravity/ -> /.gemini/antigravity-cli/)
		const oldSeg = "/.gemini/antigravity/"
		if idx := strings.Index(strings.ToLower(norm), oldSeg); idx != -1 {
			alt := norm[:idx] + "/.gemini/antigravity-cli/" + norm[idx+len(oldSeg):]
			if fi, err := os.Stat(alt); err == nil && !fi.IsDir() {
				return alt
			}
		}
	}
	if sid != "" && home != "" {
		h := strings.ReplaceAll(home, "\\", "/")
		for _, base := range []string{"antigravity-cli", "antigravity"} {
			alt := h + "/.gemini/" + base + "/brain/" + sid + "/.system_generated/logs/transcript.jsonl"
			if fi, err := os.Stat(alt); err == nil && !fi.IsDir() {
				return alt
			}
		}
	}
	return ""
}

func brainDirFromTranscript(tp, sid string) string {
	suffix := "/" + sid + "/.system_generated/logs/transcript.jsonl"
	if len(tp) > len(suffix) && strings.EqualFold(tp[len(tp)-len(suffix):], suffix) {
		return tp[:len(tp)-len(suffix)]
	}
	return ""
}

func isValidIDToken(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '_' || c == '-') {
			return false
		}
	}
	return true
}

func computeTranscriptStats(tp, sid string, extraSubs []string, stDir string) TranscriptStats {
	if tp == "" || sid == "" {
		return TranscriptStats{}
	}
	sidKey := sanitizeID(sid)
	if sidKey == "" {
		sidKey = "default"
	}
	cachePath := filepath.Join(stDir, sidKey+".tok3")

	var cache tokCache
	if b, err := os.ReadFile(cachePath); err == nil {
		_ = json.Unmarshal(b, &cache)
	}
	if cache.Files == nil {
		cache.Files = make(map[string]tokFileState)
	}

	// Discover descendant subagent transcripts via BFS over .system_generated/subagents/*.json
	type cand struct {
		path string
		id   string
		size int64
	}
	var cands []cand
	addCand := func(path, id string) {
		if fi, err := os.Stat(path); err == nil && !fi.IsDir() {
			cands = append(cands, cand{path: path, id: id, size: fi.Size()})
		}
	}

	addCand(tp, sidKey)
	if len(cands) == 0 {
		return TranscriptStats{}
	}

	brainDir := brainDirFromTranscript(tp, sid)
	if brainDir != "" {
		seen := map[string]bool{sid: true}
		queue := []string{sid}
		for qi := 0; qi < len(queue); qi++ {
			cur := queue[qi]
			saDir := filepath.Join(brainDir, cur, ".system_generated", "subagents")
			if entries, err := os.ReadDir(saDir); err == nil {
				for _, e := range entries {
					if e.IsDir() {
						continue
					}
					name := e.Name()
					if !strings.HasSuffix(name, ".json") {
						continue
					}
					uid := strings.TrimSuffix(name, ".json")
					if !isValidIDToken(uid) || seen[uid] {
						continue
					}
					seen[uid] = true
					queue = append(queue, uid)
					sp := brainDir + "/" + uid + "/.system_generated/logs/transcript.jsonl"
					addCand(sp, uid)
				}
			}
			if qi == 0 {
				for _, uid := range extraSubs {
					if !isValidIDToken(uid) || seen[uid] {
						continue
					}
					seen[uid] = true
					queue = append(queue, uid)
					sp := brainDir + "/" + uid + "/.system_generated/logs/transcript.jsonl"
					addCand(sp, uid)
				}
			}
		}
	}

	inFiles := make(map[string]bool, len(cands))
	var sigBuf strings.Builder
	for i, c := range cands {
		inFiles[c.path] = true
		if i > 0 {
			sigBuf.WriteByte(' ')
		}
		sigBuf.WriteString(strconv.FormatInt(c.size, 10))
		sigBuf.WriteByte(':')
		sigBuf.WriteString(c.id)
	}
	sig := sigBuf.String()

	needSchemaBackfill := cache.Sig != "" && cache.Version < tokCacheSchemaVersion && cache.CacheObs && cache.LastHitTS == 0 && cache.LastCR == 0 && cache.LastCW == 0
	if cache.Sig != sig || needSchemaBackfill {
		needRescan := needSchemaBackfill
		anyGrew := false

		// Rescan only if a previously counted file disappeared or shrank.
		if !needRescan {
			for path, fs := range cache.Files {
				if !inFiles[path] && fs.Offset > 0 {
					needRescan = true
					break
				}
			}
		}
		if !needRescan {
			for _, c := range cands {
				fs := cache.Files[c.path]
				if c.size < fs.Offset {
					needRescan = true
					break
				}
				if c.size > fs.Offset {
					anyGrew = true
				}
			}
		}

		if needRescan {
			cache = tokCache{
				Version: tokCacheSchemaVersion,
				Files:   make(map[string]tokFileState, len(cands)),
			}
			for _, c := range cands {
				if c.size > 0 {
					anyGrew = true
					break
				}
			}
		}

		if anyGrew {
			for _, c := range cands {
				fs := cache.Files[c.path]
				fs.IsMain = (c.path == tp)
				if c.size <= fs.Offset {
					cache.Files[c.path] = fs
					continue
				}
				parseTranscriptIncremental(c.path, &fs, &cache)
				cache.Files[c.path] = fs
			}
		}

		// Record parsed offset when present:
		// - fs.Offset > c.size (file grew mid-read): avoids a spurious cache miss next tick
		// - fs.Offset < c.size (stopped before incomplete trailing line): forces retry next tick
		var effSig strings.Builder
		for i, c := range cands {
			eff := c.size
			if fs, ok := cache.Files[c.path]; ok {
				eff = fs.Offset
			}
			if i > 0 {
				effSig.WriteByte(' ')
			}
			effSig.WriteString(strconv.FormatInt(eff, 10))
			effSig.WriteByte(':')
			effSig.WriteString(c.id)
		}
		cache.Version = tokCacheSchemaVersion
		cache.Sig = effSig.String()

		// Prune files no longer in candidate list.
		for path := range cache.Files {
			if !inFiles[path] {
				delete(cache.Files, path)
			}
		}

		writeCacheAtomic(cachePath, &cache)
	}

	lastHitTS := cache.LastHitTS
	if lastHitTS == 0 && (cache.LastCR > 0 || cache.LastCW > 0) && cache.LastTS > 86400 {
		lastHitTS = cache.LastTS
	}
	return TranscriptStats{
		OK:        true,
		TotIn:     cache.Tot[0],
		TotCW:     cache.Tot[1],
		TotCR:     cache.Tot[2],
		TotOut:    cache.Tot[3],
		FirstTS:   cache.FirstTS,
		LastTS:    cache.LastTS,
		LastHitTS: lastHitTS,
		LastIn:    cache.LastIn,
		LastCW:    cache.LastCW,
		LastCR:    cache.LastCR,
		CacheObs:  cache.CacheObs,
		LastModel: cache.LastModel,
	}
}

var (
	patInputTok   = []byte(`"input_tokens"`)
	patOutputTok  = []byte(`"output_tokens"`)
	patCreatedAt  = []byte(`"created_at"`)
)

func parseTranscriptIncremental(path string, fs *tokFileState, cache *tokCache) {
	f, err := os.Open(path)
	if err != nil {
		return
	}
	defer f.Close()

	if fs.Offset > 0 {
		if _, err := f.Seek(fs.Offset, io.SeekStart); err != nil {
			return
		}
	}

	r := bufio.NewReaderSize(f, 128*1024)
	for {
		rawLine, err := r.ReadBytes('\n')
		if len(rawLine) == 0 && err != nil {
			break
		}
		hasNL := len(rawLine) > 0 && rawLine[len(rawLine)-1] == '\n'
		trimmed := bytes.TrimSpace(rawLine)

		// If EOF without trailing newline, only consume if it is a complete JSON object.
		if !hasNL {
			if len(trimmed) == 0 {
				break
			}
			if !json.Valid(trimmed) {
				break
			}
		}

		fs.Offset += int64(len(rawLine))
		if len(trimmed) == 0 || trimmed[0] != '{' {
			if err != nil {
				break
			}
			continue
		}

		needFirstTS := fs.IsMain && cache.FirstTS == 0
		hasTok := bytes.Contains(trimmed, patInputTok) || bytes.Contains(trimmed, patOutputTok)
		if !hasTok && (!needFirstTS || !bytes.Contains(trimmed, patCreatedAt)) {
			if err != nil {
				break
			}
			continue
		}

		var entry transcriptLine
		if uerr := json.Unmarshal(trimmed, &entry); uerr == nil {
			if needFirstTS && entry.CreatedAt != "" {
				if ts := parseValidEpoch(entry.CreatedAt); ts > 0 {
					cache.FirstTS = ts
				}
			}
			if entry.InputTokens != nil || entry.OutputTokens != nil {
				var u [4]int64
				if entry.InputTokens != nil {
					u[0] = *entry.InputTokens
				}
				if entry.CacheCreationTokens != nil {
					u[1] = *entry.CacheCreationTokens
				} else if entry.CacheCreationInputToks != nil {
					u[1] = *entry.CacheCreationInputToks
				}
				if entry.CacheReadTokens != nil {
					u[2] = *entry.CacheReadTokens
				} else if entry.CacheReadInputTokens != nil {
					u[2] = *entry.CacheReadInputTokens
				}
				if entry.OutputTokens != nil {
					u[3] = *entry.OutputTokens
				}

				sid := strings.Trim(string(entry.StepIndex), `" `)
				if sid == "null" {
					sid = ""
				}
				if sid != "" && sid == fs.StepID {
					for k := 0; k < 4; k++ {
						cache.Tot[k] += u[k] - fs.Usage[k]
					}
				} else {
					for k := 0; k < 4; k++ {
						cache.Tot[k] += u[k]
					}
				}
				fs.StepID = sid
				fs.Usage = u

				if fs.IsMain && entry.Type == "PLANNER_RESPONSE" {
					ts := parseValidEpoch(entry.CreatedAt)
					if ts > 0 {
						cache.LastTS = ts
					}
					cache.LastIn = u[0]
					cache.LastCW = u[1]
					cache.LastCR = u[2]
					if entry.Model != "" {
						cache.LastModel = entry.Model
					}
					if u[1] > 0 || u[2] > 0 {
						cache.CacheObs = true
						if ts > 0 {
							cache.LastHitTS = ts
						}
					}
				}
			}
		}

		if err != nil {
			break
		}
	}
}

func writeCacheAtomic(path string, v any) {
	b, err := json.Marshal(v)
	if err != nil {
		return
	}
	writeFileAtomic(path, b)
}
