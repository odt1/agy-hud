package main

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

func normPath(p string) string {
	s := strings.ReplaceAll(strings.TrimSpace(p), "\\", "/")
	for len(s) > 1 && strings.HasSuffix(s, "/") && !(len(s) == 3 && s[1] == ':' && s[2] == '/') {
		s = strings.TrimSuffix(s, "/")
	}
	return s
}

func baseOf(p string) string {
	if len(p) == 2 && p[1] == ':' {
		return p
	}
	if len(p) == 3 && p[1] == ':' && p[2] == '/' {
		return p[:2]
	}
	if p == "/" {
		return "/"
	}
	if idx := strings.LastIndexByte(p, '/'); idx != -1 {
		return p[idx+1:]
	}
	return p
}

var rePbtxtTitle = regexp.MustCompile(`^title:\s*"(.*)"$`)

func readAnnotationTitle(cidClean, home string) string {
	if cidClean == "" || home == "" {
		return ""
	}
	annPath := filepath.Join(home, ".gemini", "antigravity-cli", "annotations", cidClean+".pbtxt")
	b, err := os.ReadFile(annPath)
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(strings.ReplaceAll(string(b), "\r", ""), "\n") {
		m := rePbtxtTitle.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		return cleanStr(unescapePbtxt(m[1]))
	}
	return ""
}

// unescapePbtxt decodes standard protobuf text string escapes including UTF-8 octal sequences.
func unescapePbtxt(s string) string {
	out := make([]byte, 0, len(s))
	for i := 0; i < len(s); i++ {
		if s[i] != '\\' || i+1 >= len(s) {
			out = append(out, s[i])
			continue
		}
		next := s[i+1]
		switch next {
		case '"', '\\', '\'':
			out = append(out, next)
			i++
		case 'n':
			out = append(out, ' ')
			i++
		case 'r':
			i++
		case 't':
			out = append(out, ' ')
			i++
		default:
			if next >= '0' && next <= '3' && i+3 < len(s) &&
				s[i+2] >= '0' && s[i+2] <= '7' &&
				s[i+3] >= '0' && s[i+3] <= '7' {
				if v, err := strconv.ParseUint(s[i+1:i+4], 8, 8); err == nil {
					out = append(out, byte(v))
					i += 3
					continue
				}
			}
			out = append(out, next)
			i++
		}
	}
	return string(out)
}

func renderTitle(p *Payload, stDir string) string {
	home := userHome()
	now := time.Now().Unix()
	cidClean := sanitizeID(p.SessionID)
	wtClean := sanitizeID(os.Getenv("WT_SESSION"))

	proj := normPath(p.ProjectDir)
	cur := normPath(p.Cwd)
	wd := cur
	if wd == "" {
		wd = proj
	}

	// Read prior title state before optional SQLite lookup so active->idle transitions
	// force a fresh descendant check (preventing premature 🔔 while depth-2 workers run).
	twStr := ""
	if p.TermWidth > 0 {
		twStr = strconv.Itoa(p.TermWidth)
	}
	userSig := fmt.Sprintf("%s|%s|%s|%s|%s", p.CycleMode, twStr, p.ModelID, p.Effort, p.VimMode)
	var prevPhase, prevUnseen, prevSig, tstatePath string
	if cidClean != "" {
		suffix := cidClean
		if wtClean != "" {
			suffix += "_" + wtClean
		}
		tstatePath = filepath.Join(stDir, suffix+".title-state")
		if b, err := os.ReadFile(tstatePath); err == nil {
			lines := strings.Split(strings.ReplaceAll(string(b), "\r", ""), "\n")
			if len(lines) > 0 {
				prevPhase = lines[0]
			}
			if len(lines) > 1 {
				prevUnseen = lines[1]
			}
			if len(lines) > 2 {
				prevSig = lines[2]
			}
		}
	}

	// Run optional SQLite depth-2+ fallback and VCS detection concurrently.
	var (
		wg        sync.WaitGroup
		dbSubRun  int
		branch    string
		branchVCS string
	)

	if p.SubRunning == 0 && (p.AgentState == "" || p.AgentState == "idle") && cidClean != "" {
		forceFresh := prevPhase == "active"
		wg.Add(1)
		go func() {
			defer wg.Done()
			dbSubRun = queryActiveDescendantSubagents(cidClean, home, stDir, now, forceFresh)
		}()
	}

	if wd != "" {
		wg.Add(1)
		go func() {
			defer wg.Done()
			branch, branchVCS = detectVCSForTitle(wd)
		}()
	}

	wg.Wait()

	subRun := p.SubRunning
	if subRun == 0 && dbSubRun > 0 {
		subRun = dbSubRun
	}

	// 1. State icon (preserving 🔔 unseen-completion -> ✅ clear on user-driven refresh)

	var icon, phase string
	unseen := "0"
	savedSig := userSig
	if p.ToolConfirm {
		icon = "⚠️"
		phase = firstNonEmpty(prevPhase, "other")
		unseen = firstNonEmpty(prevUnseen, "0")
		savedSig = firstNonEmpty(prevSig, userSig)
	} else {
		switch p.AgentState {
		case "error":
			icon, phase = "❌", "error"
		case "working":
			icon, phase = "⚡", "active"
		case "thinking":
			icon, phase = "🤔", "active"
		case "tool_use":
			icon, phase = "🔧", "active"
		case "reviewing":
			icon, phase = "👀", "active"
		case "authenticating":
			icon, phase = "🔑", "startup"
		case "initializing":
			icon, phase = "🚀", "startup"
		case "idle", "":
			if subRun > 0 {
				icon, phase = "⚡", "active"
			} else if p.TaskCount > 0 {
				icon, phase = "⚙️", "active"
			} else {
				phase = "idle"
				if cidClean != "" {
					if prevPhase == "active" {
						unseen = "1"
						savedSig = userSig
					} else if prevPhase == "idle" && prevUnseen == "1" {
						if userSig != prevSig {
							unseen = "0"
							savedSig = userSig
						} else {
							unseen = "1"
							savedSig = prevSig
						}
					}
				}
				if unseen == "1" {
					icon = "🔔"
				} else {
					icon = "✅"
				}
			}
		default:
			icon, phase = "🤖", "other"
		}
	}

	if tstatePath != "" && (phase != prevPhase || unseen != prevUnseen || savedSig != prevSig) {
		content := fmt.Sprintf("%s\n%s\n%s\n", phase, unseen, savedSig)
		writeFileAtomic(tstatePath, []byte(content))
	}

	// 2. Workspace and current subfolder
	var ws, folder string
	if proj != "" {
		ws = baseOf(proj)
		if cur != "" && !strings.EqualFold(cur, proj) {
			if strings.HasPrefix(strings.ToLower(cur), strings.ToLower(proj)+"/") {
				rel := cur[len(proj)+1:]
				rparts := strings.Split(rel, "/")
				if len(rparts) > 2 {
					folder = "…/" + rparts[len(rparts)-2] + "/" + rparts[len(rparts)-1]
				} else {
					folder = rel
				}
			} else {
				folder = baseOf(cur)
			}
		}
	} else if cur != "" {
		ws = baseOf(cur)
	}

	// 3. Branch (Git or Jujutsu)
	if branch != "" {
		branch = cutRunes(branch, 24)
	} else if p.Worktree != "" {
		branch = cutRunes(p.Worktree, 24)
	}
	if branchVCS == "jj" {
		if branch != "" {
			branch = "🥋 " + branch
		} else {
			branch = "🥋"
		}
	}

	// 4. Conversation title (live payload first, annotations/*.pbtxt fallback for #1629)
	ctitle := p.SessionName
	if ctitle == "" && cidClean != "" {
		ctitle = readAnnotationTitle(cidClean, home)
	}
	if ctitle != "" {
		ctitle = cutRunes(ctitle, 36)
	}

	// 5. Assemble plain-text single-line title
	var loc strings.Builder
	if ws != "" {
		loc.WriteString(ws)
	}
	if branch != "" {
		if loc.Len() > 0 {
			loc.WriteByte(' ')
		}
		loc.WriteByte('(')
		loc.WriteString(branch)
		loc.WriteByte(')')
	}
	if folder != "" {
		if loc.Len() > 0 {
			loc.WriteString(" · ")
		}
		loc.WriteString(folder)
	}

	var activeParts []string
	if subRun > 0 {
		activeParts = append(activeParts, fmt.Sprintf("%d sub", subRun))
	}
	if p.TaskCount > 0 {
		activeParts = append(activeParts, fmt.Sprintf("%d bg", p.TaskCount))
	}

	var parts []string
	if loc.Len() > 0 {
		parts = append(parts, loc.String())
	}
	if len(activeParts) > 0 {
		parts = append(parts, strings.Join(activeParts, ", "))
	}
	if ctitle != "" {
		parts = append(parts, ctitle)
	}
	if p.ToolConfirm {
		parts = append(parts, "confirm")
	}

	out := icon
	if len(parts) > 0 {
		out += " " + strings.Join(parts, " · ")
	}
	return out
}
