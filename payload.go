package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

type QuotaWindow struct {
	HasUsed bool
	Off     bool
	UsedPct float64
	ResetAt int64
}

type Payload struct {
	ModelRaw    string
	ModelID     string
	QuotaBucket string
	Effort      string
	FastMode    bool
	Cwd         string
	ProjectDir  string
	Worktree    string
	VCSType     string
	CtxPct      *float64
	CtxSize     *int64
	CtxTok      *int64
	TotOutJSON  *int64
	CurIn       *int64
	CurCW       *int64
	CurCR       *int64
	CurOut      *int64
	Quota5h     QuotaWindow
	Quota7d     QuotaWindow
	PCState     string
	PCHit       *float64
	PCExp       int64
	VimMode     string
	AgentName   string
	CycleMode   string
	AgentState  string
	ToolConfirm bool
	SandboxOn   bool
	SubRunning  int
	SubIDs      []string
	TaskCount   int
	ArtCount    int
	PendingIn   int
	SessionName string
	Version     string
	CostUSD     *float64
	DurationMS  *int64
	SessionID   string
	Transcript  string
	TermWidth   int
}

func cleanStr(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		if r < 0x20 || r == 0x7f {
			b.WriteByte(' ')
		} else {
			b.WriteRune(r)
		}
	}
	return strings.TrimSpace(b.String())
}

func asMap(v any) map[string]any {
	if m, ok := v.(map[string]any); ok {
		return m
	}
	return nil
}

func asSlice(v any) []any {
	if s, ok := v.([]any); ok {
		return s
	}
	return nil
}

func asString(v any) string {
	switch t := v.(type) {
	case nil:
		return ""
	case string:
		return cleanStr(t)
	case json.Number:
		return cleanStr(t.String())
	case float64:
		return cleanStr(strconv.FormatFloat(t, 'f', -1, 64))
	case bool:
		if t {
			return "true"
		}
		return "false"
	default:
		return ""
	}
}

func asBool(v any) bool {
	if b, ok := v.(bool); ok {
		return b
	}
	return false
}

func asFloatPtr(v any) *float64 {
	switch t := v.(type) {
	case json.Number:
		if f, err := t.Float64(); err == nil && !math.IsNaN(f) && !math.IsInf(f, 0) {
			return &f
		}
	case float64:
		if !math.IsNaN(t) && !math.IsInf(t, 0) {
			return &t
		}
	case string:
		s := strings.TrimSpace(t)
		if s != "" {
			if f, err := strconv.ParseFloat(s, 64); err == nil && !math.IsNaN(f) && !math.IsInf(f, 0) {
				return &f
			}
		}
	}
	return nil
}

func asIntPtr(v any) *int64 {
	f := asFloatPtr(v)
	if f == nil {
		return nil
	}
	n := int64(math.Round(*f))
	return &n
}

func asInt(v any) int {
	p := asIntPtr(v)
	if p == nil {
		return 0
	}
	return int(*p)
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}

func parseEpoch(v any) int64 {
	switch t := v.(type) {
	case json.Number:
		if f, err := t.Float64(); err == nil {
			return normalizeEpoch(f)
		}
	case float64:
		return normalizeEpoch(t)
	case string:
		s := strings.TrimSpace(t)
		if s == "" {
			return 0
		}
		if f, err := strconv.ParseFloat(s, 64); err == nil {
			return normalizeEpoch(f)
		}
		if ts, err := time.Parse(time.RFC3339Nano, s); err == nil {
			return ts.Unix()
		}
		if ts, err := time.Parse(time.RFC3339, s); err == nil {
			return ts.Unix()
		}
	}
	return 0
}

func normalizeEpoch(f float64) int64 {
	if math.IsNaN(f) || math.IsInf(f, 0) {
		return 0
	}
	if f > 1e12 {
		f /= 1000.0
	}
	return int64(math.Floor(f))
}

func parseValidEpoch(v any) int64 {
	ep := parseEpoch(v)
	if ep > 86400 {
		return ep
	}
	return 0
}

var (
	re3PModel     = regexp.MustCompile(`claude|opus|sonnet|haiku|gpt|(^|[^a-z])o[134]($|[^a-z])|codex|anthropic|openai`)
	reFlashModel  = regexp.MustCompile(`flash|hydrogen|helium`)
	reActiveSub   = regexp.MustCompile(`^(running|working|thinking|tool_use|in_progress|active)$`)
	reAny5h       = regexp.MustCompile(`(?i)5h|five[_-]?hour`)
	reAny7d       = regexp.MustCompile(`(?i)week|7d`)
	re3P5h        = regexp.MustCompile(`(?i)(3p|claude|gpt).*5h`)
	re3P7d        = regexp.MustCompile(`(?i)(3p|claude|gpt).*(week|7d)`)
	reGemini5h    = regexp.MustCompile(`(?i)gemini.*5h`)
	reGemini7d    = regexp.MustCompile(`(?i)gemini.*(week|7d)`)
	reBucketTrim  = regexp.MustCompile(`(?i)[_-]?(5h|five[_-]?hour|weekly|7d)$`)
)

func parseQuotaWindow(m map[string]any) QuotaWindow {
	if m == nil {
		return QuotaWindow{}
	}
	if asBool(m["disabled"]) {
		return QuotaWindow{Off: true}
	}
	var qw QuotaWindow
	if rf := asFloatPtr(m["remaining_fraction"]); rf != nil {
		u := (1.0 - *rf) * 100.0
		if u < 0 {
			u = 0
		} else if u > 100 {
			u = 100
		}
		qw.HasUsed = true
		qw.UsedPct = u
	} else if up := asFloatPtr(m["used_percentage"]); up != nil {
		qw.HasUsed = true
		qw.UsedPct = *up
	}
	qw.ResetAt = parseValidEpoch(m["reset_time"])
	if qw.ResetAt == 0 {
		qw.ResetAt = parseValidEpoch(m["resets_at"])
	}
	return qw
}

func pickQuota(q map[string]any, modelHint, quotaBucket string) (map[string]any, map[string]any) {
	if q == nil {
		return nil, nil
	}
	ml := strings.ToLower(modelHint)
	keys := make([]string, 0, len(q))
	for k := range q {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	var prefs5, prefs7 []string
	var pat5, pat7 *regexp.Regexp
	switch {
	case re3PModel.MatchString(ml):
		prefs5 = []string{"3p-5h", "3p-five-hour", "claude-5h", "claude-five-hour", "gpt-5h", "gpt-five-hour"}
		prefs7 = []string{"3p-weekly", "3p-7d", "claude-weekly", "claude-7d", "gpt-weekly", "gpt-7d"}
		pat5, pat7 = re3P5h, re3P7d
	case reFlashModel.MatchString(ml):
		prefs5 = []string{"gemini-flash-5h", "gemini-5h", "gemini-five-hour"}
		prefs7 = []string{"gemini-flash-weekly", "gemini-weekly", "gemini-7d"}
		pat5, pat7 = reGemini5h, reGemini7d
	default:
		prefs5 = []string{"gemini-pro-5h", "gemini-5h", "gemini-five-hour"}
		prefs7 = []string{"gemini-pro-weekly", "gemini-weekly", "gemini-7d"}
		pat5, pat7 = reGemini5h, reGemini7d
	}

	// agy 1.6.5+ supplies model.quota_bucket pointing directly to the tightest active
	// governing bucket (resolving Orchestrator planner families automatically). Pin that
	// bucket and prepend sibling keys from the same bucket family.
	var pinned5, pinned7 map[string]any
	if quotaBucket != "" {
		if bm := asMap(q[quotaBucket]); bm != nil {
			if reAny5h.MatchString(quotaBucket) {
				pinned5 = bm
			} else if reAny7d.MatchString(quotaBucket) {
				pinned7 = bm
			}
			fam := strings.TrimRight(reBucketTrim.ReplaceAllString(quotaBucket, ""), "-_")
			if fam != "" {
				prefs5 = append([]string{fam + "-5h", fam + "-five-hour"}, prefs5...)
				prefs7 = append([]string{fam + "-weekly", fam + "-7d"}, prefs7...)
			}
		}
	}

	findKey := func(prefs []string, pat, anyPat *regexp.Regexp) map[string]any {
		for _, k := range prefs {
			if m := asMap(q[k]); m != nil {
				return m
			}
		}
		for _, k := range keys {
			if pat.MatchString(k) {
				if m := asMap(q[k]); m != nil {
					return m
				}
			}
		}
		for _, k := range keys {
			if anyPat.MatchString(k) {
				if m := asMap(q[k]); m != nil {
					return m
				}
			}
		}
		return nil
	}

	q5 := pinned5
	if q5 == nil {
		q5 = findKey(prefs5, pat5, reAny5h)
	}
	q7 := pinned7
	if q7 == nil {
		q7 = findKey(prefs7, pat7, reAny7d)
	}
	return q5, q7
}

func parsePayload(raw []byte) (*Payload, error) {
	// Strip UTF-8 BOM if present.
	raw = bytes.TrimPrefix(raw, []byte{0xEF, 0xBB, 0xBF})
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var top any
	if err := dec.Decode(&top); err != nil {
		return nil, err
	}
	root := asMap(top)
	if root == nil {
		return nil, errors.New("root JSON value is not an object")
	}

	p := &Payload{}

	model := asMap(root["model"])
	effortObj := asMap(root["effort"])
	p.ModelRaw = firstNonEmpty(asString(model["display_name"]), asString(model["id"]))
	p.ModelID = firstNonEmpty(asString(model["id"]), asString(model["display_name"]))
	p.QuotaBucket = asString(model["quota_bucket"])
	p.Effort = firstNonEmpty(asString(model["effort"]), asString(effortObj["level"]))
	p.FastMode = asBool(root["fast_mode"])

	ws := asMap(root["workspace"])
	wtObj := asMap(root["worktree"])
	p.Cwd = firstNonEmpty(asString(ws["current_dir"]), asString(root["cwd"]))
	p.ProjectDir = asString(ws["project_dir"])
	p.Worktree = firstNonEmpty(asString(ws["git_worktree"]), asString(wtObj["name"]))

	vcs := asMap(root["vcs"])
	p.VCSType = asString(vcs["type"])

	cw := asMap(root["context_window"])
	if cw != nil {
		p.CtxPct = asFloatPtr(cw["used_percentage"])
		p.CtxSize = asIntPtr(cw["context_window_size"])
		p.CtxTok = asIntPtr(cw["total_input_tokens"])
		p.TotOutJSON = asIntPtr(cw["total_output_tokens"])
		if cu := asMap(cw["current_usage"]); cu != nil {
			p.CurIn = asIntPtr(cu["input_tokens"])
			p.CurCW = asIntPtr(cu["cache_creation_input_tokens"])
			p.CurCR = asIntPtr(cu["cache_read_input_tokens"])
			p.CurOut = asIntPtr(cu["output_tokens"])
		}
	}

	q5m, q7m := pickQuota(asMap(root["quota"]), p.ModelID+" "+p.ModelRaw, p.QuotaBucket)
	if rl := asMap(root["rate_limits"]); rl != nil {
		if q5m == nil {
			q5m = asMap(rl["five_hour"])
		}
		if q7m == nil {
			q7m = asMap(rl["seven_day"])
		}
	}
	p.Quota5h = parseQuotaWindow(q5m)
	p.Quota7d = parseQuotaWindow(q7m)

	if pc := asMap(root["prompt_cache"]); pc != nil {
		if asBool(pc["caching_observed"]) {
			if asBool(pc["warm"]) {
				p.PCState = "warm"
			} else {
				p.PCState = "cold"
			}
		}
		p.PCHit = asFloatPtr(pc["hit_ratio"])
		p.PCExp = parseValidEpoch(pc["expires_at"])
	}

	if vim := asMap(root["vim"]); vim != nil {
		p.VimMode = asString(vim["mode"])
	}
	if ag := asMap(root["agent"]); ag != nil {
		p.AgentName = asString(ag["name"])
	}
	p.CycleMode = asString(root["cycle_mode"])
	p.AgentState = asString(root["agent_state"])
	p.ToolConfirm = asBool(root["tool_confirmation_pending"])
	if sb := asMap(root["sandbox"]); sb != nil {
		p.SandboxOn = asBool(sb["enabled"])
	}

	for _, item := range asSlice(root["subagents"]) {
		sm := asMap(item)
		if sm == nil {
			continue
		}
		st := strings.ToLower(asString(sm["status"]))
		if reActiveSub.MatchString(st) {
			p.SubRunning++
		}
		if id := firstNonEmpty(asString(sm["conversation_id"]), asString(sm["id"])); id != "" {
			p.SubIDs = append(p.SubIDs, id)
		}
	}

	p.TaskCount = asInt(root["task_count"])
	p.ArtCount = asInt(root["artifact_count"])
	p.PendingIn = asInt(root["pending_input_count"])
	p.SessionName = firstNonEmpty(asString(root["conversation_title"]), asString(root["session_name"]))
	p.Version = asString(root["version"])

	if cost := asMap(root["cost"]); cost != nil {
		p.CostUSD = asFloatPtr(cost["total_usd"])
		if p.CostUSD == nil {
			p.CostUSD = asFloatPtr(cost["total_cost_usd"])
		}
		p.DurationMS = asIntPtr(cost["total_duration_ms"])
	}

	p.SessionID = firstNonEmpty(asString(root["conversation_id"]), asString(root["session_id"]))
	p.Transcript = asString(root["transcript_path"])
	p.TermWidth = asInt(root["terminal_width"])

	if len(root) == 0 {
		return nil, errors.New("empty JSON object")
	}

	return p, nil
}
