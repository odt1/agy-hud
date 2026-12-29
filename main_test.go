package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestInferEffectiveContextCap(t *testing.T) {
	cases := []struct {
		name    string
		tok     int64
		size    int64
		pct     float64
		wantCap int64
	}{
		{"neon_512k_mid", 180000, 1048576, 35.16, 512000},
		{"neon_512k_high", 475000, 1048576, 92.77, 512000},
		{"neon_512k_overflow_2652", 566500, 1048576, 110.64, 512000},
		{"neon_512k_low_fractional", 5000, 1048576, 0.98, 512000},
		{"raw_1m_aligned", 200000, 1048576, 19.07, 1048576},
		{"custom_override_320k", 160000, 1048576, 50.0, 320000},
		{"claude_200k_aligned", 100000, 200000, 50.0, 200000},
	}
	for _, tc := range cases {
		got := inferEffectiveContextCap(tc.tok, tc.size, tc.pct)
		if got != tc.wantCap {
			t.Errorf("%s: got %d, want %d", tc.name, got, tc.wantCap)
		}
	}
}

func TestModelsMatch164(t *testing.T) {
	if !modelsMatch("gemini-4-neon-xhigh", "gemini-4-neon-xhigh") {
		t.Error("exact match failed")
	}
	if !modelsMatch("gemini-pro-orchestrator-neon", "gemini-4-neon-high") {
		t.Error("orchestrator-neon should match neon planner")
	}
	if !modelsMatch("gemini-pro-orchestrator-neon", "gemini-helium-high") {
		t.Error("orchestrator-neon should match helium executor")
	}
	if !modelsMatch("gemini-pro-orchestrator", "gemini-4-carbon-high") {
		t.Error("orchestrator-carbon should match carbon planner")
	}
	if modelsMatch("claude-opus-5-5-high", "gemini-4-neon-xhigh") {
		t.Error("claude vs gemini should not match")
	}
}

func TestFormatDejaRaw(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{`deja · OrderServiceImpl.cs · 1 earlier: “Forensic code review comp…” 1d ago`, `OrderServiceI… · 1 earlier`},
		{`deja · GEMINI.md · 9 earlier: “Let's make simple…” 1d ago`, `GEMINI.md · 9 earlier`},
		{`deja · 24 recalls · 79.9 KB ctx today · 60.8 KB injected · ~55×`, `24r · 60.8KB`},
		{`deja · quiet today · 12 agent recalls this week, 45.2 KB`, `12r/wk · 45.2KB`},
		{`deja · indexing 3 sessions…`, `indexing`},
		{`deja · off here`, `off`},
		{`deja · 0 B injected`, ``},
	}
	for _, tc := range cases {
		got := formatDejaRaw(tc.in)
		if got != tc.want {
			t.Errorf("formatDejaRaw(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestTranscriptDepth2BFSAndIncremental(t *testing.T) {
	tmp := t.TempDir()
	brain := filepath.Join(tmp, "brain")
	stDir := filepath.Join(tmp, "cache")

	mainID := "main-1111"
	sub1ID := "sub1-2222"
	sub2ID := "sub2-3333"
	emptyID := "sub0-4444"

	mkFile := func(p, content string) {
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	mainTP := filepath.Join(brain, mainID, ".system_generated", "logs", "transcript.jsonl")
	sub1TP := filepath.Join(brain, sub1ID, ".system_generated", "logs", "transcript.jsonl")
	sub2TP := filepath.Join(brain, sub2ID, ".system_generated", "logs", "transcript.jsonl")
	emptyTP := filepath.Join(brain, emptyID, ".system_generated", "logs", "transcript.jsonl")

	mkFile(filepath.Join(brain, mainID, ".system_generated", "subagents", sub1ID+".json"), `{}`)
	mkFile(filepath.Join(brain, mainID, ".system_generated", "subagents", emptyID+".json"), `{}`)
	mkFile(filepath.Join(brain, sub1ID, ".system_generated", "subagents", sub2ID+".json"), `{}`)

	// Main has duplicate step_index 2 (should replace 100 -> 150) + non-token line
	mkFile(mainTP, strings.Join([]string{
		`{"step_index":1,"type":"USER","created_at":"2026-12-26T09:00:00Z"}`,
		`{"step_index":2,"type":"PLANNER_RESPONSE","created_at":"2026-12-26T09:01:00Z","model":"gemini-4-neon-xhigh","input_tokens":100,"cache_read_tokens":500,"output_tokens":20}`,
		`{"step_index":2,"type":"PLANNER_RESPONSE","created_at":"2026-12-26T09:01:05Z","model":"gemini-4-neon-xhigh","input_tokens":150,"cache_read_tokens":500,"output_tokens":30}`,
	}, "\n")+"\n")
	mkFile(sub1TP, `{"step_index":1,"type":"PLANNER_RESPONSE","input_tokens":200,"output_tokens":40}`+"\n")
	mkFile(sub2TP, `{"step_index":1,"type":"PLANNER_RESPONSE","input_tokens":300,"output_tokens":50}`+"\n")
	mkFile(emptyTP, "")

	tpFwd := strings.ReplaceAll(mainTP, "\\", "/")
	s1 := computeTranscriptStats(tpFwd, mainID, nil, stDir)
	if !s1.OK || s1.TotIn != 650 || s1.TotOut != 120 || s1.TotCR != 500 || s1.LastModel != "gemini-4-neon-xhigh" || !s1.CacheObs {
		t.Fatalf("initial scan mismatch: %+v", s1)
	}

	// Append to depth-2 subagent -> incremental update
	f, err := os.OpenFile(sub2TP, os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = f.WriteString(`{"step_index":2,"type":"PLANNER_RESPONSE","input_tokens":50,"output_tokens":10}` + "\n")
	_ = f.Close()

	s2 := computeTranscriptStats(tpFwd, mainID, nil, stDir)
	if s2.TotIn != 700 || s2.TotOut != 130 {
		t.Fatalf("incremental scan mismatch: %+v", s2)
	}

	// Mtime touch without size change should hit cache with identical values
	now := time.Now().Add(time.Minute)
	_ = os.Chtimes(mainTP, now, now)
	s3 := computeTranscriptStats(tpFwd, mainID, nil, stDir)
	if s3.TotIn != 700 || s3.TotOut != 130 {
		t.Fatalf("mtime-only cache mismatch: %+v", s3)
	}
}

func TestTitleBellLifecycleAndPbtxt(t *testing.T) {
	stDir := t.TempDir()
	// 1. Active state
	pActive, err := parsePayload([]byte(`{"conversation_id":"sess-bell","agent_state":"working","workspace":{"project_dir":"C:/Projects/my-app","current_dir":"C:/Projects/my-app"},"conversation_title":"Test","terminal_width":160,"model":{"id":"gemini-4-neon-xhigh","effort":"xhigh"}}`))
	if err != nil {
		t.Fatal(err)
	}
	got1 := renderTitle(pActive, stDir)
	if !strings.HasPrefix(got1, "⚡ my-app") {
		t.Fatalf("expected ⚡, got %q", got1)
	}

	// 2. Active -> Idle should show 🔔
	pIdle, _ := parsePayload([]byte(`{"conversation_id":"sess-bell","agent_state":"idle","workspace":{"project_dir":"C:/Projects/my-app","current_dir":"C:/Projects/my-app"},"conversation_title":"Test","terminal_width":160,"model":{"id":"gemini-4-neon-xhigh","effort":"xhigh"}}`))
	got2 := renderTitle(pIdle, stDir)
	if !strings.HasPrefix(got2, "🔔 my-app") {
		t.Fatalf("expected 🔔 on active->idle, got %q", got2)
	}

	// 3. Another idle tick with same user_sig keeps 🔔
	got3 := renderTitle(pIdle, stDir)
	if !strings.HasPrefix(got3, "🔔 my-app") {
		t.Fatalf("expected 🔔 to persist, got %q", got3)
	}

	// 4. User-driven refresh (e.g. Shift+Tab cycle_mode change) clears 🔔 -> ✅
	pAck, _ := parsePayload([]byte(`{"conversation_id":"sess-bell","agent_state":"idle","cycle_mode":"plan","workspace":{"project_dir":"C:/Projects/my-app","current_dir":"C:/Projects/my-app"},"conversation_title":"Test","terminal_width":160,"model":{"id":"gemini-4-neon-xhigh","effort":"xhigh"}}`))
	got4 := renderTitle(pAck, stDir)
	if !strings.HasPrefix(got4, "✅ my-app") {
		t.Fatalf("expected ✅ after user-driven refresh, got %q", got4)
	}

	// Octal pbtxt unescaping
	if u := unescapePbtxt(`Fix \342\200\224 \"test\"`); u != `Fix — "test"` {
		t.Fatalf("unescapePbtxt got %q", u)
	}
}

func TestStatuslineWidthAndDejaPreservationAt160(t *testing.T) {
	stDir := t.TempDir()
	// Pre-seed deja cache so test doesn't depend on live deja
	writeCacheAtomic(filepath.Join(stDir, "test-160.deja.json"), &dejaCache{
		TS:  time.Now().Unix(),
		Raw: `deja · OrderServiceImpl.cs · 1 earlier: “Forensic” 1d ago`,
	})

	r5h := time.Now().Add(2 * time.Hour).UTC().Format(time.RFC3339)
	r7d := time.Now().Add(72 * time.Hour).UTC().Format(time.RFC3339)
	raw := []byte(`{
		"cwd": "C:/Projects/my-app",
		"conversation_id": "test-160",
		"conversation_title": "API Refactor 🚀 Static Analysis",
		"model": {"id": "gemini-4-neon-xhigh", "display_name": "Gemini Neon (XHigh)", "effort": "xhigh"},
		"workspace": {"current_dir": "C:/Projects/my-app", "project_dir": "C:/Projects/my-app"},
		"version": "1.6.4",
		"context_window": {
			"total_input_tokens": 475000,
			"total_output_tokens": 45000,
			"context_window_size": 1048576,
			"used_percentage": 92.77,
			"current_usage": {"input_tokens": 5767, "output_tokens": 558, "cache_creation_input_tokens": 0, "cache_read_input_tokens": 455348}
		},
		"quota": {
			"gemini-5h": {"remaining_fraction": 0.52, "reset_time": "` + r5h + `"},
			"gemini-weekly": {"remaining_fraction": 0.67, "reset_time": "` + r7d + `"}
		},
		"agent_state": "working",
		"subagents": [{"name":"a","status":"working"},{"name":"b","status":"running"}],
		"terminal_width": 160
	}`)
	p, err := parsePayload(raw)
	if err != nil {
		t.Fatal(err)
	}
	out := renderStatusline(p, raw, stDir)
	lines := strings.Split(out, "\n")
	if len(lines) != 2 {
		t.Fatalf("expected 2 lines, got %d", len(lines))
	}
	for i, ln := range lines {
		w := visibleWidth(ln)
		if w != 158 {
			t.Errorf("line %d visible width = %d, want 158; line=%q", i+1, w, reANSI.ReplaceAllString(ln, ""))
		}
	}
	clean2 := reANSI.ReplaceAllString(lines[1], "")
	if !strings.Contains(clean2, "93% 475k/512k") {
		t.Errorf("expected 93%% 475k/512k on line 2, got %q", clean2)
	}
	if !strings.Contains(clean2, "OrderServ… · 1 earlier") && !strings.Contains(clean2, "OrderServiceI… · 1 earlier") {
		t.Errorf("expected deja pill preserved at width 160 by shrinking bars first, got %q", clean2)
	}
	clean1 := reANSI.ReplaceAllString(lines[0], "")
	if !strings.Contains(clean1, iSub+" 2") {
		t.Errorf("expected 2 active subagents (working+running) on line 1, got %q", clean1)
	}
}

func TestGeminiCacheHitAndLastHitTime(t *testing.T) {
	tmp := t.TempDir()
	stDir := filepath.Join(tmp, "cache")
	now := time.Now().Truncate(time.Second)
	hitAt := now.Add(-20 * time.Minute)
	wantTime := pastTime(hitAt.Unix(), now.Unix())

	tp := filepath.Join(tmp, "brain", "sess-gem", ".system_generated", "logs", "transcript.jsonl")
	if err := os.MkdirAll(filepath.Dir(tp), 0o755); err != nil {
		t.Fatal(err)
	}
	line := `{"step_index":1,"type":"PLANNER_RESPONSE","created_at":"` + hitAt.UTC().Format(time.RFC3339) + `","model":"gemini-4-neon-xhigh","input_tokens":3000,"cache_read_tokens":97000,"output_tokens":500}` + "\n"
	if err := os.WriteFile(tp, []byte(line), 0o644); err != nil {
		t.Fatal(err)
	}

	// 1. Gemini 20m after hit: should show "97% hit @HH:MM" (no fake "cold")
	tpJSON := strings.ReplaceAll(tp, "\\", "/")
	rawGem := []byte(`{"cwd":"C:/Projects/my-app","conversation_id":"sess-gem","transcript_path":"` + tpJSON + `","model":{"id":"gemini-4-neon-xhigh","display_name":"Gemini Neon (XHigh)","effort":"xhigh"},"terminal_width":160}`)
	pGem, err := parsePayload(rawGem)
	if err != nil {
		t.Fatal(err)
	}
	outGem := reANSI.ReplaceAllString(renderStatusline(pGem, rawGem, stDir), "")
	wantSeg := iCache + " 97% hit @" + wantTime
	if !strings.Contains(outGem, wantSeg) {
		t.Errorf("expected %q in Gemini statusline, got %q", wantSeg, outGem)
	}
	if strings.Contains(outGem, "cold") {
		t.Errorf("unexpected 'cold' on same-model Gemini statusline: %q", outGem)
	}

	// 2. Switched model (Gemini -> Claude): should show "cold"
	rawSw := []byte(`{"cwd":"C:/Projects/my-app","conversation_id":"sess-gem","transcript_path":"` + tpJSON + `","model":{"id":"claude-opus-5-5-high","display_name":"Claude Opus 5.5 (High)","effort":"high"},"terminal_width":160}`)
	pSw, _ := parsePayload(rawSw)
	outSw := reANSI.ReplaceAllString(renderStatusline(pSw, rawSw, stDir), "")
	if !strings.Contains(outSw, iCache+" cold") {
		t.Errorf("expected cold after model switch, got %q", outSw)
	}

	// 3. Claude 20m after hit: still uses exact 5-min TTL -> "97% hit cold"
	tpC := filepath.Join(tmp, "brain", "sess-cl", ".system_generated", "logs", "transcript.jsonl")
	_ = os.MkdirAll(filepath.Dir(tpC), 0o755)
	lineC := `{"step_index":1,"type":"PLANNER_RESPONSE","created_at":"` + hitAt.UTC().Format(time.RFC3339) + `","model":"claude-opus-5-5-high","input_tokens":3000,"cache_read_tokens":97000,"output_tokens":500}` + "\n"
	_ = os.WriteFile(tpC, []byte(lineC), 0o644)
	tpCJSON := strings.ReplaceAll(tpC, "\\", "/")
	rawCl := []byte(`{"cwd":"C:/Projects/my-app","conversation_id":"sess-cl","transcript_path":"` + tpCJSON + `","model":{"id":"claude-opus-5-5-high","display_name":"Claude Opus 5.5 (High)","effort":"high"},"terminal_width":160}`)
	pCl, _ := parsePayload(rawCl)
	outCl := reANSI.ReplaceAllString(renderStatusline(pCl, rawCl, stDir), "")
	if !strings.Contains(outCl, iCache+" 97% hit cold") {
		t.Errorf("expected Claude 5m TTL cold, got %q", outCl)
	}
}

func TestTranscriptIncompleteTrailingLineAndBackfill(t *testing.T) {
	tmp := t.TempDir()
	stDir := filepath.Join(tmp, "cache")
	tp := filepath.Join(tmp, "brain", "sess-tail", ".system_generated", "logs", "transcript.jsonl")
	if err := os.MkdirAll(filepath.Dir(tp), 0o755); err != nil {
		t.Fatal(err)
	}

	line1 := `{"step_index":1,"type":"PLANNER_RESPONSE","created_at":"2026-12-26T09:00:00Z","model":"gemini-4-neon-xhigh","input_tokens":100,"cache_read_tokens":500,"output_tokens":10}` + "\n"
	partial := `{"step_index":2,"type":"PLANNER_RESPONSE","input_tokens":200`
	if err := os.WriteFile(tp, []byte(line1+partial), 0o644); err != nil {
		t.Fatal(err)
	}

	tpFwd := strings.ReplaceAll(tp, "\\", "/")
	s1 := computeTranscriptStats(tpFwd, "sess-tail", nil, stDir)
	if s1.TotIn != 100 || s1.TotOut != 10 {
		t.Fatalf("pass 1 mismatch: %+v", s1)
	}

	// Finish the incomplete trailing line in-place (even if total size later changes by completing JSON)
	rest := `,"output_tokens":25}` + "\n"
	f, err := os.OpenFile(tp, os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = f.WriteString(rest)
	_ = f.Close()

	s2 := computeTranscriptStats(tpFwd, "sess-tail", nil, stDir)
	if s2.TotIn != 300 || s2.TotOut != 35 {
		t.Fatalf("pass 2 after flushing trailing line mismatch: %+v", s2)
	}

	// Simulate incomplete trailing line whose bytes are overwritten in-place to valid JSON of identical length!
	sameLenIncomplete := `{"step_index":3,"type":"PLANNER_RESPONSE","input_tokens":400,                  ` // 79 bytes, invalid JSON, no \n
	sameLenComplete := `{"step_index":3,"type":"PLANNER_RESPONSE","input_tokens":400,"output_tokens":5}`   // 79 bytes, valid JSON, no \n
	if len(sameLenIncomplete) != len(sameLenComplete) {
		t.Fatalf("test setup error: %d != %d", len(sameLenIncomplete), len(sameLenComplete))
	}
	baseContent := line1 + partial + rest
	if err := os.WriteFile(tp, []byte(baseContent+sameLenIncomplete), 0o644); err != nil {
		t.Fatal(err)
	}
	s3 := computeTranscriptStats(tpFwd, "sess-tail", nil, stDir)
	if s3.TotIn != 300 {
		t.Fatalf("pass 3 should skip incomplete tail, got %+v", s3)
	}
	if err := os.WriteFile(tp, []byte(baseContent+sameLenComplete), 0o644); err != nil {
		t.Fatal(err)
	}
	s4 := computeTranscriptStats(tpFwd, "sess-tail", nil, stDir)
	if s4.TotIn != 700 || s4.TotOut != 40 {
		t.Fatalf("pass 4 same-size completed tail must be parsed (not skipped by cache sig), got %+v", s4)
	}
}

func TestCaseInsensitiveTranscriptPaths(t *testing.T) {
	tmp := t.TempDir()
	realTP := filepath.Join(tmp, ".gemini", "antigravity-cli", "brain", "AbCd-1234", ".system_generated", "logs", "transcript.jsonl")
	if err := os.MkdirAll(filepath.Dir(realTP), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(realTP, []byte("{}\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	mixedOld := strings.ReplaceAll(filepath.Join(tmp, ".Gemini", "Antigravity", "brain", "abcd-1234", ".system_generated", "logs", "transcript.jsonl"), "\\", "/")
	got := resolveTranscriptPath(mixedOld, "abcd-1234", tmp)
	if got == "" {
		t.Fatalf("expected case-insensitive #744 path resolution to succeed for %q", mixedOld)
	}
	if b := brainDirFromTranscript(got, "ABCD-1234"); b == "" {
		t.Fatalf("expected case-insensitive brainDirFromTranscript for %q", got)
	}
}

func TestBMPEmojiAndVS16Width(t *testing.T) {
	cases := []struct {
		s    string
		want int
	}{
		{"✅", 2},
		{"❌", 2},
		{"⚡", 2},
		{"✨", 2},
		{"⚠️", 2},
		{"⚙️", 2},
		{"🚀", 2},
		{"🥋", 2},
		{iModel, 1},
		{"█", 1},
		{"─", 1},
		{"a✅b⚠️c", 7},
	}
	for _, tc := range cases {
		if got := visibleWidth(tc.s); got != tc.want {
			t.Errorf("visibleWidth(%q) = %d, want %d", tc.s, got, tc.want)
		}
	}
}

func TestSharedDejaBackoffAndCappedBuffer(t *testing.T) {
	stDir := t.TempDir()
	now := time.Now().Unix()
	writeCacheAtomic(filepath.Join(stDir, "tab2.deja.json"), &dejaCache{
		TS:  now - 60, // expired TTL
		Raw: `deja · Foo.cs · 3 earlier: “hi” 1d ago`,
	})
	writeFileAtomic(filepath.Join(stDir, "deja.backoff"), []byte("9999999999\n"))

	t0 := time.Now()
	got := getDejaShort("tab2", []byte(`{}`), stDir, userHome(), now)
	if got != "Foo.cs · 3 earlier" {
		t.Errorf("expected cached text during shared backoff, got %q", got)
	}
	if time.Since(t0) > 50*time.Millisecond {
		t.Errorf("shared backoff should not spawn deja.exe (took %v)", time.Since(t0))
	}

	cb := &cappedBuffer{max: 10}
	n, err := cb.Write([]byte("0123456789abcdef"))
	if err != nil || n != 16 || string(cb.Bytes()) != "0123456789" {
		t.Fatalf("cappedBuffer mismatch: n=%d err=%v bytes=%q", n, err, string(cb.Bytes()))
	}

	if _, err := parsePayload([]byte(`{}`)); err == nil {
		t.Errorf("expected error for empty JSON object")
	}
}

func TestStatuslineAnnotationFallbackAndNarrowFrame(t *testing.T) {
	tmp := t.TempDir()
	stDir := filepath.Join(tmp, "cache")
	ann := filepath.Join(tmp, ".gemini", "antigravity-cli", "annotations", "cid-1629.pbtxt")
	if err := os.MkdirAll(filepath.Dir(ann), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(ann, []byte("title: \"Recovered #1629 Title\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	origHome := os.Getenv("USERPROFILE")
	t.Setenv("USERPROFILE", tmp)
	defer os.Setenv("USERPROFILE", origHome)

	raw := []byte(`{"cwd":"C:/Projects/my-app","conversation_id":"cid-1629","model":{"id":"gemini-4-neon-xhigh","display_name":"Gemini Neon (XHigh)","effort":"xhigh"},"terminal_width":160}`)
	p, err := parsePayload(raw)
	if err != nil {
		t.Fatal(err)
	}
	out := reANSI.ReplaceAllString(renderStatusline(p, raw, stDir), "")
	if !strings.Contains(out, "Recovered #1629 Title") {
		t.Errorf("expected annotation fallback title on Line 1, got %q", out)
	}

	// Narrow frameLine with empty right side must not emit trailing space
	var L, R side
	L.add(0, cModel, 231, "Very Long Unbreakable Model Name Here")
	line := reANSI.ReplaceAllString(frameLine(&L, &R, "╭─", "─╮", 20, 4, nil), "")
	if strings.HasSuffix(line, " ") {
		t.Errorf("narrow frameLine with empty right side had trailing space: %q", line)
	}
}

func TestQuotaBucket165(t *testing.T) {
	// Orchestrator with a Claude planner reports model.quota_bucket = "3p-weekly":
	// must select 3p-5h and 3p-weekly instead of defaulting to gemini buckets.
	raw := []byte(`{
		"model": {"id": "gemini-pro-orchestrator", "display_name": "Orchestrator", "quota_bucket": "3p-weekly"},
		"quota": {
			"gemini-5h": {"remaining_fraction": 0.90},
			"gemini-weekly": {"remaining_fraction": 0.80},
			"3p-5h": {"remaining_fraction": 0.40},
			"3p-weekly": {"remaining_fraction": 0.25}
		}
	}`)
	p, err := parsePayload(raw)
	if err != nil {
		t.Fatal(err)
	}
	if !p.Quota5h.HasUsed || int(p.Quota5h.UsedPct+0.5) != 60 {
		t.Errorf("expected 3p-5h used=60%%, got %+v", p.Quota5h)
	}
	if !p.Quota7d.HasUsed || int(p.Quota7d.UsedPct+0.5) != 75 {
		t.Errorf("expected 3p-weekly used=75%%, got %+v", p.Quota7d)
	}
}

func TestSubagentCacheHitAndInvalidation(t *testing.T) {
	tmp := t.TempDir()
	stDir := filepath.Join(tmp, "cache")
	saDir := filepath.Join(tmp, ".gemini", "antigravity-cli", "brain", "sess-sub", ".system_generated", "subagents")
	if err := os.MkdirAll(saDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(saDir, "a.json"), []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}

	now := time.Now().Unix()
	writeCacheAtomic(filepath.Join(stDir, "sess-sub.sub.json"), &subagentCache{
		TS:      now,
		SaCount: 1,
		Count:   2,
	})

	// Warm hit within TTL (no DB exists, so returning 2 proves cache was hit without spawning sqlite3)
	if got := queryActiveDescendantSubagents("sess-sub", tmp, stDir, now+1, false); got != 2 {
		t.Fatalf("expected cached count 2, got %d", got)
	}

	// forceFresh bypasses cache (and since no DB exists in temp home, returns 0)
	if got := queryActiveDescendantSubagents("sess-sub", tmp, stDir, now+1, true); got != 0 {
		t.Fatalf("expected forceFresh to bypass cache and return 0, got %d", got)
	}

	// Adding a new subagent manifest invalidates cache immediately even within TTL
	if err := os.WriteFile(filepath.Join(saDir, "b.json"), []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := queryActiveDescendantSubagents("sess-sub", tmp, stDir, now+1, false); got != 0 {
		t.Fatalf("expected new manifest to invalidate cache and return 0, got %d", got)
	}
}
