package main

import (
	"fmt"
	"math"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
)

// 256-color Powerlevel10k Rainbow palette.
const (
	cFrame   = 242
	cDir     = 31
	cGit     = 76
	cDirty   = 178
	cWt      = 180
	cDur     = 101
	cTime    = 66
	cAgent   = 215
	cMode    = 109
	cVim     = 150
	cSession = 166
	cModel   = 99
	cEffort  = 135
	cCost    = 136
	cTasks   = 60
	cSandbox = 28
	cErr     = 160
	cWait    = 178

	cCtx   = 233
	cTok   = 234
	c5h    = 235
	c7d    = 236
	cCache = 238
	cDeja  = 238
	cVer   = 239
	cTrack = 240
)

const (
	gTailL = "\ue0b6"
	gTailR = "\ue0b4"
	gSepL  = "\ue0b0"
	gSepR  = "\ue0b2"
	gHeadL = "▓▒░"
	gHeadR = "░▒▓"
	gThinL = "\ue0b1"
	gThinR = "\ue0b3"

	iDir     = "\uf07c"
	iBranch  = "\uf418"
	iWt      = "\uf1bb"
	iWarn    = "\uf071"
	iAgent   = "\uf0c0"
	iMode    = "\uf013"
	iSandbox = "\uf132"
	iSession = "\uf02b"
	iModel   = "\uf477"
	iEffort  = "\uf0e4"
	iFast    = "\uf0e7"
	iSub     = "\uf0e8"
	iTask    = "\uf085"
	iArt     = "\uf15c"
	iDur     = "\uf252"
	iTime    = "\uf43a"
	iCtx     = "\uf442"
	iReset   = "\uf021"
	iCache   = "\uf1c0"
	iDeja    = "\uf1da"
	iVer     = "\uf489"

	escReset  = "\x1b[0m"
	escBold   = "\x1b[1m"
	escUnbold = "\x1b[22m"
)

func fg(c int) string { return fmt.Sprintf("\x1b[38;5;%dm", c) }
func bg(c int) string { return fmt.Sprintf("\x1b[48;5;%dm", c) }

type segment struct {
	prio int
	bg   int
	fg   int
	text string
	dead bool
}

type side struct {
	segs []segment
}

func (s *side) add(prio, bgc, fgc int, text string) int {
	s.segs = append(s.segs, segment{prio: prio, bg: bgc, fg: fgc, text: text})
	return len(s.segs) - 1
}

func (s *side) appendLast(extra string) {
	for i := len(s.segs) - 1; i >= 0; i-- {
		if !s.segs[i].dead {
			s.segs[i].text += extra
			return
		}
	}
}

func (s *side) topPrio() (int, int) {
	tp, ti := 0, -1
	for i := range s.segs {
		if !s.segs[i].dead && s.segs[i].prio > tp {
			tp = s.segs[i].prio
			ti = i
		}
	}
	return tp, ti
}

func (s *side) renderLeft() (string, int) {
	var o strings.Builder
	prev := -1
	w := 0
	for i := range s.segs {
		if s.segs[i].dead {
			continue
		}
		seg := s.segs[i]
		if prev == -1 {
			o.WriteString(fg(seg.bg))
			o.WriteString(gTailL)
		} else if prev == seg.bg {
			o.WriteString(fg(cFrame))
			o.WriteString(gThinL)
		} else {
			o.WriteString(fg(prev))
			o.WriteString(bg(seg.bg))
			o.WriteString(gSepL)
		}
		o.WriteString(bg(seg.bg))
		o.WriteString(fg(seg.fg))
		o.WriteByte(' ')
		o.WriteString(seg.text)
		o.WriteByte(' ')
		w += visibleWidth(seg.text) + 3
		prev = seg.bg
	}
	if prev != -1 {
		o.WriteString(escReset)
		o.WriteString(fg(prev))
		o.WriteString(gHeadL)
		o.WriteString(escReset)
		w += 3
	}
	return o.String(), w
}

func (s *side) renderRight() (string, int) {
	var o strings.Builder
	prev := -1
	w := 0
	for i := range s.segs {
		if s.segs[i].dead {
			continue
		}
		seg := s.segs[i]
		if prev == -1 {
			o.WriteString(escReset)
			o.WriteString(fg(seg.bg))
			o.WriteString(gHeadR)
			w += 2
		} else if prev == seg.bg {
			o.WriteString(fg(cFrame))
			o.WriteString(gThinR)
		} else {
			o.WriteString(fg(seg.bg))
			o.WriteString(bg(prev))
			o.WriteString(gSepR)
		}
		o.WriteString(bg(seg.bg))
		o.WriteString(fg(seg.fg))
		o.WriteByte(' ')
		o.WriteString(seg.text)
		o.WriteByte(' ')
		w += visibleWidth(seg.text) + 3
		prev = seg.bg
	}
	if prev != -1 {
		o.WriteString(escReset)
		o.WriteString(fg(prev))
		o.WriteString(gTailR)
		o.WriteString(escReset)
		w += 1
	}
	return o.String(), w
}

func frameLine(left, right *side, leftCorner, rightCorner string, cols, shrinkAt int, shrink func() bool) string {
	var lo, ro string
	var lw, rw, n int
	for {
		lo, lw = left.renderLeft()
		ro, rw = right.renderRight()
		n = cols - 4 - lw - rw
		if n >= 1 {
			break
		}
		lp, li := left.topPrio()
		rp, ri := right.topPrio()
		if lp < shrinkAt && rp < shrinkAt && shrink != nil && shrink() {
			continue
		}
		if lp >= rp && lp > 0 {
			left.segs[li].dead = true
		} else if rp > 0 {
			right.segs[ri].dead = true
		} else {
			break
		}
	}
	if n >= 1 {
		fill := strings.Repeat(" ", n)
		return fg(cFrame) + leftCorner + escReset + lo + fg(cFrame) + fill + escReset + ro + fg(cFrame) + rightCorner + escReset
	}
	if ro == "" {
		return fg(cFrame) + leftCorner + escReset + lo
	}
	if lo == "" {
		return fg(cFrame) + leftCorner + escReset + ro
	}
	return fg(cFrame) + leftCorner + escReset + lo + " " + ro
}

var reANSI = regexp.MustCompile(`\x1b\[[0-9;:]*m`)

func visibleWidth(s string) int {
	clean := reANSI.ReplaceAllString(s, "")
	runes := []rune(clean)
	w := 0
	for i, r := range runes {
		cw := runeCellWidth(r)
		// Variation Selector-16 (\ufe0f) requests 2-cell emoji presentation for the preceding rune.
		if cw == 1 && i+1 < len(runes) && runes[i+1] == '\ufe0f' {
			cw = 2
		}
		w += cw
	}
	return w
}

func runeCellWidth(r rune) int {
	if r == 0 || r == '\ufe0f' || r == '\ufe0e' || r == '\u200d' {
		return 0
	}
	if unicode.Is(unicode.Mn, r) || unicode.Is(unicode.Me, r) || unicode.Is(unicode.Cf, r) {
		return 0
	}
	// Nerd Font Private Use Areas are single-cell in Windows Terminal.
	if (r >= 0xE000 && r <= 0xF8FF) || (r >= 0xF0000 && r <= 0xFFFFD) {
		return 1
	}
	// Emoji / wide pictographs / CJK ideographs occupy 2 cells.
	if isWideRune(r) {
		return 2
	}
	return 1
}

func isWideRune(r rune) bool {
	switch {
	case r >= 0x1100 && r <= 0x115F:
		return true
	case r == 0x231A || r == 0x231B || (r >= 0x23E9 && r <= 0x23EC) || r == 0x23F0 || r == 0x23F3:
		return true
	case r == 0x25FD || r == 0x25FE || r == 0x2614 || r == 0x2615 || (r >= 0x2648 && r <= 0x2653):
		return true
	case r == 0x267F || r == 0x2693 || r == 0x26A1 || r == 0x26AA || r == 0x26AB || r == 0x26BD || r == 0x26BE:
		return true
	case r == 0x26C4 || r == 0x26C5 || r == 0x26CE || r == 0x26D4 || r == 0x26EA || r == 0x26F2 || r == 0x26F3 || r == 0x26F5 || r == 0x26FA || r == 0x26FD:
		return true
	case r == 0x2705 || r == 0x270A || r == 0x270B || r == 0x2728 || r == 0x274C || r == 0x274E || (r >= 0x2753 && r <= 0x2755) || r == 0x2757 || (r >= 0x2795 && r <= 0x2797) || r == 0x27B0 || r == 0x27BF:
		return true
	case r == 0x2B1B || r == 0x2B1C || r == 0x2B50 || r == 0x2B55:
		return true
	case r >= 0x2E80 && r <= 0x303E:
		return true
	case r >= 0x3041 && r <= 0x33FF:
		return true
	case r >= 0x3400 && r <= 0x4DBF:
		return true
	case r >= 0x4E00 && r <= 0xA4CF:
		return true
	case r >= 0xAC00 && r <= 0xD7A3:
		return true
	case r >= 0xF900 && r <= 0xFAFF:
		return true
	case r >= 0xFE10 && r <= 0xFE19:
		return true
	case r >= 0xFE30 && r <= 0xFE6F:
		return true
	case r >= 0xFF00 && r <= 0xFF60:
		return true
	case r >= 0xFFE0 && r <= 0xFFE6:
		return true
	case r >= 0x1F300 && r <= 0x1FAFF:
		return true
	case r >= 0x20000 && r <= 0x3FFFD:
		return true
	}
	return false
}

func cutRunes(s string, max int) string {
	r := []rune(s)
	if len(r) > max && max > 1 {
		return string(r[:max-1]) + "…"
	}
	return s
}

func pcol(pct int) string {
	switch {
	case pct >= 90:
		return fg(196)
	case pct >= 75:
		return fg(208)
	case pct >= 50:
		return fg(220)
	default:
		return fg(114)
	}
}

func meter(pctFloat float64, barW, segFG int, allowOver100 bool) string {
	p := int(math.Round(pctFloat))
	if p < 0 {
		p = 0
	}
	barP := p
	if barP > 100 {
		barP = 100
		if !allowOver100 {
			p = 100
		}
	}
	col := pcol(p)
	n := (barP*barW + 50) / 100
	if n > barW {
		n = barW
	}
	on := strings.Repeat("█", n)
	off := strings.Repeat("░", barW-n)
	return fmt.Sprintf("%s%s%s%s %s%d%%%s", col, on, fg(cTrack), off, col, p, fg(segFG))
}

func humanTokens(n int64) string {
	if n < 0 {
		n = 0
	}
	var s string
	switch {
	case n >= 1_000_000:
		s = fmt.Sprintf("%d.%dM", n/1_000_000, (n%1_000_000)/100_000)
	case n >= 100_000:
		s = fmt.Sprintf("%dk", n/1_000)
	case n >= 1_000:
		s = fmt.Sprintf("%d.%dk", n/1_000, (n%1_000)/100)
	default:
		return strconv.FormatInt(n, 10)
	}
	s = strings.Replace(s, ".0k", "k", 1)
	s = strings.Replace(s, ".0M", "M", 1)
	return s
}

func spanSeconds(d int64) string {
	if d < 0 {
		d = 0
	}
	switch {
	case d >= 86400:
		return fmt.Sprintf("%dd%dh", d/86400, (d%86400)/3600)
	case d >= 3600:
		return fmt.Sprintf("%dh%02dm", d/3600, (d%3600)/60)
	case d >= 60:
		return fmt.Sprintf("%dm", d/60)
	default:
		return fmt.Sprintf("%ds", d)
	}
}

func atTime(epoch, now int64) string {
	d := epoch - now
	if d <= 0 {
		return "now"
	}
	t := time.Unix(epoch, 0).Local()
	if d < 86400 {
		return t.Format("15:04")
	}
	return t.Format("Mon 15:04")
}

func pastTime(epoch, now int64) string {
	tNow := time.Unix(now, 0).Local()
	t := time.Unix(epoch, 0).Local()
	if tNow.Format("2006-01-02") == t.Format("2006-01-02") {
		return t.Format("15:04")
	}
	if now-epoch < 518400 {
		return t.Format("Mon 15:04")
	}
	return t.Format("Jan 02")
}

func atDay(epoch, now int64) string {
	d := epoch - now
	if d <= 0 {
		return "now"
	}
	tNow := time.Unix(now, 0).Local()
	t := time.Unix(epoch, 0).Local()
	if tNow.Format("2006-01-02") == t.Format("2006-01-02") {
		return t.Format("15:04")
	}
	if d <= 604800 {
		return t.Format("Mon 15:04")
	}
	return t.Format("Jan 02")
}

var (
	reNonAlnum   = regexp.MustCompile(`[^a-z0-9]+`)
	reEffortTail = regexp.MustCompile(`(?i)^(.*)\s+\((low|medium|high|xhigh|extra|max)\)$`)
)

func normModel(s string) string {
	n := reNonAlnum.ReplaceAllString(strings.ToLower(s), "-")
	return strings.Trim(n, "-")
}

func modelsMatch(active, last string) bool {
	a := normModel(active)
	b := normModel(last)
	if a == "" || b == "" || a == b {
		return true
	}
	if strings.Contains(b, a) || strings.Contains(a, b) {
		return true
	}
	// Handle agy 1.6.4 Orchestrator model IDs paired with planner/executor transcript models.
	if strings.Contains(a, "orchestrator") {
		if strings.Contains(a, "neon") {
			return strings.Contains(b, "neon") || strings.Contains(b, "helium") || strings.Contains(b, "hydrogen") || strings.Contains(b, "orchestrator")
		}
		// Orchestrator (Carbon) has id "gemini-pro-orchestrator"
		return strings.Contains(b, "carbon") || strings.Contains(b, "helium") || strings.Contains(b, "hydrogen") || strings.Contains(b, "orchestrator")
	}
	return false
}

// inferEffectiveContextCap reconciles agy 1.5.30+'s compaction-ceiling used_percentage
// against raw context_window_size (e.g., 512k compaction ceiling on a 1M Neon window).
func inferEffectiveContextCap(ctxTok, ctxSize int64, usedPct float64) int64 {
	if ctxSize <= 0 {
		return 0
	}
	isFractional := usedPct != math.Trunc(usedPct)
	if ctxTok <= 0 || usedPct < 0.5 || (!isFractional && usedPct < 2.0) {
		return ctxSize
	}
	rawPct := float64(ctxTok) * 100.0 / float64(ctxSize)
	if rawPct <= 0 {
		return ctxSize
	}
	ratio := usedPct / rawPct
	if ratio >= 0.88 && ratio <= 1.12 {
		return ctxSize
	}
	implied := float64(ctxTok) * 100.0 / usedPct
	if implied < 16_000 || implied > float64(ctxSize)*1.05 {
		return ctxSize
	}
	// Snap to standard compaction ceiling rungs when within 4%.
	rungs := []int64{64_000, 128_000, 160_000, 200_000, 256_000, 320_000, 384_000, 512_000, 640_000, 768_000, 1_000_000, 1_048_576}
	for _, r := range rungs {
		if math.Abs(implied-float64(r))/float64(r) <= 0.04 {
			return r
		}
	}
	return int64(math.Round(implied/1000.0)) * 1000
}

func envInt(name string, def int) int {
	if v := strings.TrimSpace(os.Getenv(name)); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			return n
		}
	}
	return def
}

func renderStatusline(p *Payload, raw []byte, stDir string) string {
	now := time.Now().Unix()
	home := userHome()
	homeFwd := strings.ReplaceAll(home, "\\", "/")

	// Run all I/O-bound subsystems concurrently so wall time = max(...) instead of sum(...).
	var (
		wg        sync.WaitGroup
		tStats    TranscriptStats
		vcsInfo   VCSInfo
		dejaShort string
		dbSubRun  int
	)

	rTpath := resolveTranscriptPath(p.Transcript, p.SessionID, home)
	if rTpath != "" {
		wg.Add(1)
		go func() {
			defer wg.Done()
			tStats = computeTranscriptStats(rTpath, p.SessionID, p.SubIDs, stDir)
		}()
	}

	wd := strings.ReplaceAll(p.Cwd, "\\", "/")
	if wd != "" {
		wg.Add(1)
		go func() {
			defer wg.Done()
			vcsInfo = detectVCSForStatusline(wd)
		}()
	}

	wg.Add(1)
	go func() {
		defer wg.Done()
		dejaShort = getDejaShort(p.SessionID, raw, stDir, home, now)
	}()

	if p.SubRunning == 0 && p.SessionID != "" {
		wg.Add(1)
		go func() {
			defer wg.Done()
			dbSubRun = queryActiveDescendantSubagents(p.SessionID, home, stDir, now, false)
		}()
	}

	wg.Wait()

	subRun := p.SubRunning
	if subRun == 0 && dbSubRun > 0 {
		subRun = dbSubRun
	}

	var L1, R1, L2, R2 side

	// ---- Line 1, left: model, effort, directory, session, vcs, dirty, worktree ----
	model := p.ModelRaw
	if model == "" {
		model = "?"
	}
	if p.Effort != "" {
		if m := reEffortTail.FindStringSubmatch(model); m != nil {
			model = m[1]
		}
	}
	L1.add(0, cModel, 231, iModel+" "+escBold+model+escUnbold)

	var effParts []string
	if p.Effort != "" {
		effParts = append(effParts, iEffort+" "+p.Effort)
	}
	if p.FastMode {
		effParts = append(effParts, iFast+" fast")
	}
	if len(effParts) > 0 {
		L1.add(1, cEffort, 231, strings.Join(effParts, " "))
	}

	d := wd
	if homeFwd != "" && (strings.EqualFold(wd, homeFwd) || strings.HasPrefix(strings.ToLower(wd), strings.ToLower(homeFwd)+"/")) {
		d = "~" + wd[len(homeFwd):]
	}
	if d == "" {
		d = "?"
	}
	dirParts := strings.Split(d, "/")
	dirKeep := 7
	makeDirText := func() string {
		var disp string
		if len(dirParts) > dirKeep {
			disp = "…/" + strings.Join(dirParts[len(dirParts)-dirKeep:], "/")
		} else {
			disp = strings.Join(dirParts, "/")
		}
		return fg(253) + iDir + " " + fg(231) + escBold + disp + escUnbold
	}
	dirIdx := L1.add(0, cDir, 231, makeDirText())
	shrinkDir := func() bool {
		if dirKeep >= len(dirParts) {
			dirKeep = len(dirParts)
		}
		if dirKeep <= 1 {
			return false
		}
		dirKeep--
		L1.segs[dirIdx].text = makeDirText()
		return true
	}

	sname := p.SessionName
	if sname == "" && p.SessionID != "" {
		sname = readAnnotationTitle(sanitizeID(p.SessionID), home)
	}
	if sname != "" {
		L1.add(7, cSession, 231, iSession+" "+cutRunes(sname, 22))
	}

	wt := p.Worktree
	hasVCS := false
	if vcsInfo.Kind == "jj" && vcsInfo.Branch != "" {
		L1.add(0, cGit, 16, "🥋 "+cutRunes(vcsInfo.Branch, 32))
		hasVCS = true
	} else if vcsInfo.Kind == "git" && (vcsInfo.Branch != "" || vcsInfo.Detached) {
		var gtxt string
		if vcsInfo.Detached {
			gtxt = fg(22) + "@" + fg(16) + vcsInfo.OID
		} else {
			gtxt = iBranch + " " + cutRunes(vcsInfo.Branch, 32)
		}
		if vcsInfo.Ahead > 0 {
			gtxt += fmt.Sprintf(" ↑%d", vcsInfo.Ahead)
		}
		if vcsInfo.Behind > 0 {
			gtxt += fmt.Sprintf(" ↓%d", vcsInfo.Behind)
		}
		L1.add(0, cGit, 16, gtxt)
		hasVCS = true
	}
	if hasVCS {
		var dirtyParts []string
		if vcsInfo.Conflicts > 0 {
			dirtyParts = append(dirtyParts, fmt.Sprintf("%s~%d%s", fg(124), vcsInfo.Conflicts, fg(16)))
		}
		if vcsInfo.Staged > 0 {
			dirtyParts = append(dirtyParts, fmt.Sprintf("+%d", vcsInfo.Staged))
		}
		if vcsInfo.Modified > 0 {
			dirtyParts = append(dirtyParts, fmt.Sprintf("!%d", vcsInfo.Modified))
		}
		if len(dirtyParts) > 0 {
			L1.add(0, cDirty, 16, strings.Join(dirtyParts, " "))
		}
		if vcsInfo.Untracked > 0 {
			L1.appendLast(fmt.Sprintf(" ?%d", vcsInfo.Untracked))
		}
		if wt == "" && vcsInfo.Worktree != "" {
			wt = vcsInfo.Worktree
		}
	}
	if wt != "" {
		L1.add(1, cWt, 16, iWt+" "+wt)
	}

	// ---- Line 1, right: alert, agent, mode, sandbox, active work, vim, cost, duration, time ----
	if p.ToolConfirm {
		R1.add(0, cWait, 16, iWarn+" confirm")
	} else if p.AgentState == "error" {
		R1.add(0, cErr, 231, iWarn+" error")
	}
	if p.AgentName != "" {
		R1.add(1, cAgent, 16, iAgent+" "+p.AgentName)
	}
	if p.CycleMode != "" {
		mlbl := p.CycleMode
		if mlbl == "accept-edits" {
			mlbl = "edits"
		}
		R1.add(5, cMode, 16, iMode+" "+mlbl)
	}
	if p.SandboxOn {
		R1.add(3, cSandbox, 231, iSandbox+" sandbox")
	}
	var jobParts []string
	if subRun > 0 {
		jobParts = append(jobParts, fmt.Sprintf("%s %d", iSub, subRun))
	}
	if p.TaskCount > 0 {
		jobParts = append(jobParts, fmt.Sprintf("%s %d", iTask, p.TaskCount))
	}
	if p.ArtCount > 0 {
		jobParts = append(jobParts, fmt.Sprintf("%s %d", iArt, p.ArtCount))
	}
	if p.PendingIn > 0 {
		jobParts = append(jobParts, fmt.Sprintf("+%d", p.PendingIn))
	}
	if len(jobParts) > 0 {
		R1.add(3, cTasks, 231, strings.Join(jobParts, " "))
	}
	if p.VimMode != "" {
		R1.add(2, cVim, 16, p.VimMode)
	}
	if p.CostUSD != nil && *p.CostUSD > 0 {
		R1.add(3, cCost, 231, fmt.Sprintf("≈$%.2f", *p.CostUSD))
	}
	if p.DurationMS != nil && *p.DurationMS > 0 {
		R1.add(4, cDur, 231, spanSeconds(*p.DurationMS/1000)+" "+iDur)
	} else if tStats.FirstTS > 86400 && now >= tStats.FirstTS {
		R1.add(4, cDur, 231, spanSeconds(now-tStats.FirstTS)+" "+iDur)
	}
	if tStats.LastTS > 86400 {
		R1.add(2, cTime, 231, pastTime(tStats.LastTS, now)+" "+iTime)
	}

	// ---- Line 2, left: context, session tokens, 5h, 7d, prompt cache ----
	ctxW, q5W, q7W := 10, 8, 8
	ctxIdx, q5Idx, q7Idx := -1, -1, -1

	makeCtxText := func() string {
		if p.CtxPct == nil {
			return iCtx + " —"
		}
		m := iCtx + " " + meter(*p.CtxPct, ctxW, 231, true)
		if p.CtxTok != nil && p.CtxSize != nil && *p.CtxSize > 0 {
			effCap := inferEffectiveContextCap(*p.CtxTok, *p.CtxSize, *p.CtxPct)
			m += " " + humanTokens(*p.CtxTok) + "/" + humanTokens(effCap)
		}
		return m
	}
	makeQ5Text := func() string {
		m := meter(p.Quota5h.UsedPct, q5W, 231, false)
		if p.Quota5h.ResetAt > 0 {
			return "5h " + m + " " + iReset + " " + atTime(p.Quota5h.ResetAt, now)
		}
		return "5h " + m
	}
	makeQ7Text := func() string {
		m := meter(p.Quota7d.UsedPct, q7W, 231, false)
		if p.Quota7d.ResetAt > 0 {
			return "7d " + m + " " + iReset + " " + atDay(p.Quota7d.ResetAt, now)
		}
		return "7d " + m
	}

	if p.CtxPct != nil {
		ctxIdx = L2.add(0, cCtx, 231, makeCtxText())
	} else {
		L2.add(0, cCtx, 231, iCtx+" —")
	}

	// Tokens processed fresh (in + cache_creation + out; cache reads excluded).
	if tStats.OK && (tStats.TotIn+tStats.TotCW+tStats.TotOut) > 0 {
		tot := tStats.TotIn + tStats.TotCW + tStats.TotOut
		L2.add(2, cTok, 231, fmt.Sprintf("Σ %s · %s out", humanTokens(tot), humanTokens(tStats.TotOut)))
	} else if p.CurIn != nil || p.TotOutJSON != nil {
		var fi, fcw, fo int64
		if p.CurIn != nil {
			fi = *p.CurIn
		}
		if p.CurCW != nil {
			fcw = *p.CurCW
		}
		if p.TotOutJSON != nil {
			fo = *p.TotOutJSON
		} else if p.CurOut != nil {
			fo = *p.CurOut
		}
		if fi+fcw+fo > 0 {
			L2.add(2, cTok, 231, fmt.Sprintf("Σ %s · %s out", humanTokens(fi+fcw+fo), humanTokens(fo)))
		}
	}

	if p.Quota5h.Off {
		L2.add(0, c5h, 245, "5h off")
	} else if p.Quota5h.HasUsed {
		q5Idx = L2.add(0, c5h, 231, makeQ5Text())
	}

	if p.Quota7d.Off {
		L2.add(3, c7d, 245, "7d off")
	} else if p.Quota7d.HasUsed {
		q7Idx = L2.add(3, c7d, 231, makeQ7Text())
	}

	// Prompt cache signal: prefer native .prompt_cache, else derive from current_usage + transcript.
	// Claude models keep an exact 5-minute TTL countdown; Gemini models (best-effort implicit cache
	// with no fixed TTL) display hit% + last hit clock time instead of a synthetic warm/cold flag.
	cacheState := p.PCState
	hitPct := -1
	cexp := p.PCExp
	var lastHitTS int64
	if cacheState != "" {
		if p.PCHit != nil {
			hitPct = int(math.Round(*p.PCHit * 100.0))
		}
	} else {
		var ci, ccw, ccr int64
		if p.CurIn != nil {
			ci = *p.CurIn
		} else {
			ci = tStats.LastIn
		}
		if p.CurCW != nil {
			ccw = *p.CurCW
		} else {
			ccw = tStats.LastCW
		}
		if p.CurCR != nil {
			ccr = *p.CurCR
		} else {
			ccr = tStats.LastCR
		}
		cDenom := ci + ccw + ccr
		if tStats.CacheObs || ccr > 0 || ccw > 0 || (tStats.LastTS > 0 && ci >= 2048) {
			activeM := firstNonEmpty(p.ModelID, p.ModelRaw)
			if tStats.LastModel != "" && activeM != "" && !modelsMatch(activeM, tStats.LastModel) {
				cacheState = "cold"
				hitPct = -1
				cexp = 0
			} else {
				if cDenom > 0 {
					hitPct = int((ccr*100 + cDenom/2) / cDenom)
				}
				al := strings.ToLower(activeM)
				isClaude := strings.Contains(al, "claude") || strings.Contains(al, "opus") || strings.Contains(al, "sonnet") || strings.Contains(al, "haiku")
				if isClaude {
					ttl := int64(envInt("AGY_CACHE_TTL_CLAUDE", 300))
					if tStats.LastTS > 86400 {
						cexp = tStats.LastTS + ttl
						if now < cexp {
							cacheState = "warm"
						} else {
							cacheState = "cold"
							cexp = 0
						}
					} else if ccr > 0 || ccw > 0 {
						cacheState = "warm"
					} else {
						cacheState = "cold"
					}
				} else {
					cacheState = "observed"
					lastHitTS = tStats.LastHitTS
				}
			}
		}
	}

	if cacheState != "" {
		t := iCache
		if hitPct >= 0 {
			hc := 208
			if hitPct >= 80 {
				hc = 114
			} else if hitPct >= 50 {
				hc = 220
			}
			t += fmt.Sprintf(" %s%d%% hit%s", fg(hc), hitPct, fg(231))
		}
		switch cacheState {
		case "observed":
			if lastHitTS > 86400 {
				t += fmt.Sprintf(" %s@%s%s", fg(250), pastTime(lastHitTS, now), fg(231))
			}
		case "warm":
			if cexp > 0 {
				t += fmt.Sprintf(" %s→%s%s", fg(114), atTime(cexp, now), fg(231))
			} else {
				t += fmt.Sprintf(" %swarm%s", fg(114), fg(231))
			}
		default:
			t += fmt.Sprintf(" %scold%s", fg(203), fg(231))
		}
		L2.add(0, cCache, 231, t)
	}

	// ---- Line 2, right: deja + version ----
	dejaIdx := -1
	if dejaShort != "" {
		dejaIdx = R2.add(6, cDeja, 250, iDeja+" "+dejaShort)
	}
	if p.Version != "" {
		R2.add(5, cVer, 250, iVer+" "+p.Version)
	}

	dejaTrimmed := false
	shrinkL2 := func() bool {
		if ctxIdx >= 0 && !L2.segs[ctxIdx].dead && ctxW > 6 && ctxW >= q5W+2 {
			ctxW -= 2
			L2.segs[ctxIdx].text = makeCtxText()
			return true
		}
		shrunk := false
		if q5Idx >= 0 && !L2.segs[q5Idx].dead && q5W > 4 {
			q5W -= 2
			if q5W < 4 {
				q5W = 4
			}
			L2.segs[q5Idx].text = makeQ5Text()
			shrunk = true
		}
		if q7Idx >= 0 && !L2.segs[q7Idx].dead && q7W > 4 {
			q7W -= 2
			if q7W < 4 {
				q7W = 4
			}
			L2.segs[q7Idx].text = makeQ7Text()
			shrunk = true
		}
		if shrunk {
			return true
		}
		if ctxIdx >= 0 && !L2.segs[ctxIdx].dead && ctxW > 4 {
			ctxW--
			L2.segs[ctxIdx].text = makeCtxText()
			return true
		}
		if !dejaTrimmed && dejaIdx >= 0 && !R2.segs[dejaIdx].dead {
			dejaTrimmed = true
			if parts := strings.SplitN(dejaShort, " · ", 2); len(parts) == 2 && len([]rune(parts[0])) > 10 {
				R2.segs[dejaIdx].text = iDeja + " " + cutRunes(parts[0], 10) + " · " + parts[1]
				return true
			}
		}
		return false
	}

	rawCols := p.TermWidth
	if rawCols == 0 {
		rawCols = envInt("COLUMNS", 120)
	}
	if rawCols < 40 {
		rawCols = 120
	}
	cols := rawCols - envInt("AGY_STATUSLINE_MARGIN", 2)

	// Line 1: drop low-priority session/mode (prio >= 4) before shrinking directory path.
	l1 := frameLine(&L1, &R1, "╭─", "─╮", cols, 4, shrinkDir)
	// Line 2: shrink wide meter bars BEFORE dropping deja (6) and version (5),
	// so ~150-170 col terminals keep deja visible instead of leaving blank space.
	l2 := frameLine(&L2, &R2, "╰─", "─╯", cols, 7, shrinkL2)

	return l1 + "\n" + l2
}
