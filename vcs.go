package main

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

type VCSInfo struct {
	Kind      string // "git", "jj", ""
	Branch    string
	OID       string
	Detached  bool
	Ahead     int
	Behind    int
	Staged    int
	Modified  int
	Untracked int
	Conflicts int
	Worktree  string
}

func findVCSRoot(start string) (root string, kind string) {
	d := normPath(start)
	if d == "" {
		return "", ""
	}
	if fi, err := os.Stat(d); err != nil || !fi.IsDir() {
		return "", ""
	}
	for {
		if fi, err := os.Stat(filepath.Join(d, ".jj")); err == nil && fi.IsDir() {
			return d, "jj"
		}
		if _, err := os.Stat(filepath.Join(d, ".git")); err == nil {
			return d, "git"
		}
		parent := parentDir(d)
		if parent == "" || parent == d {
			return "", ""
		}
		d = parent
	}
}

func parentDir(d string) string {
	idx := strings.LastIndexByte(d, '/')
	if idx <= 0 {
		return ""
	}
	p := d[:idx]
	// Stop at Windows drive root like "C:"
	if len(p) == 2 && p[1] == ':' {
		return ""
	}
	return p
}

// detectGitHeadZeroFork reads .git/HEAD directly without spawning git.exe.
func detectGitHeadZeroFork(repoRoot string) (branch string, oid string, detached bool, wt string) {
	dotGit := filepath.Join(repoRoot, ".git")
	fi, err := os.Stat(dotGit)
	if err != nil {
		return "", "", false, ""
	}
	gitDir := dotGit
	if !fi.IsDir() {
		b, err := os.ReadFile(dotGit)
		if err != nil {
			return "", "", false, ""
		}
		line := strings.TrimSpace(strings.SplitN(string(b), "\n", 2)[0])
		line = strings.TrimSpace(strings.TrimPrefix(line, "gitdir:"))
		line = strings.ReplaceAll(line, "\\", "/")
		if line == "" {
			return "", "", false, ""
		}
		if idx := strings.LastIndex(line, "/worktrees/"); idx != -1 {
			wt = strings.TrimSpace(line[idx+len("/worktrees/"):])
			if slash := strings.IndexByte(wt, '/'); slash != -1 {
				wt = wt[:slash]
			}
		}
		if !strings.HasPrefix(line, "/") && !(len(line) >= 3 && line[1] == ':' && line[2] == '/') {
			gitDir = filepath.Join(repoRoot, line)
		} else {
			gitDir = line
		}
	}

	hb, err := os.ReadFile(filepath.Join(gitDir, "HEAD"))
	if err != nil {
		return "", "", false, wt
	}
	head := strings.TrimSpace(strings.SplitN(string(hb), "\n", 2)[0])
	switch {
	case strings.HasPrefix(head, "ref: refs/heads/"):
		return strings.TrimPrefix(head, "ref: refs/heads/"), "", false, wt
	case strings.HasPrefix(head, "ref: "):
		return strings.TrimPrefix(head, "ref: "), "", false, wt
	case len(head) >= 7:
		return "", head[:7], true, wt
	case head != "":
		return "", head, true, wt
	default:
		return "", "", false, wt
	}
}

func detectJJBranch(repoRoot string) string {
	out, err := runCmdBounded(
		300*time.Millisecond,
		nil,
		nil,
		"jj", "-R", repoRoot, "log", "-r", "@", "--no-graph", "--ignore-working-copy", "--color=never",
		"-T", `coalesce(local_bookmarks.map(|b| b.name()).join(","), change_id.shortest(8))`,
	)
	if err != nil {
		return ""
	}
	line := strings.TrimSpace(strings.SplitN(strings.ReplaceAll(string(out), "\r", ""), "\n", 2)[0])
	return line
}

// detectVCSForTitle uses zero-fork .git/HEAD for Git and bounded jj for Jujutsu.
func detectVCSForTitle(dir string) (branch string, kind string) {
	root, k := findVCSRoot(dir)
	if k == "" {
		return "", ""
	}
	if k == "jj" {
		return detectJJBranch(root), "jj"
	}
	br, oid, det, _ := detectGitHeadZeroFork(root)
	if det {
		return "@" + oid, "git"
	}
	return br, "git"
}

// detectVCSForStatusline skips spawning anything outside VCS repos, runs bounded
// git status inside Git repos (falling back to zero-fork HEAD on timeout), and
// supports Jujutsu (including dirty/worktree counts in colocated .jj + .git repos).
func detectVCSForStatusline(dir string) VCSInfo {
	root, k := findVCSRoot(dir)
	if k == "" {
		return VCSInfo{}
	}
	if k == "jj" {
		_, gitErr := os.Stat(filepath.Join(root, ".git"))
		if gitErr != nil {
			br := detectJJBranch(root)
			if br == "" {
				return VCSInfo{}
			}
			return VCSInfo{Kind: "jj", Branch: br}
		}
		// Colocated .jj + .git: fetch jj bookmark/change and git dirty/worktree stats in parallel.
		var wg sync.WaitGroup
		var jjBr string
		var gitInfo VCSInfo
		wg.Add(2)
		go func() {
			defer wg.Done()
			jjBr = detectJJBranch(root)
		}()
		go func() {
			defer wg.Done()
			gitInfo = detectGitStatus(dir, root)
		}()
		wg.Wait()
		if jjBr != "" {
			gitInfo.Kind = "jj"
			gitInfo.Branch = jjBr
			gitInfo.Detached = false
			return gitInfo
		}
		return gitInfo
	}
	return detectGitStatus(dir, root)
}

func detectGitStatus(dir, root string) VCSInfo {
	_, _, _, wt := detectGitHeadZeroFork(root)
	out, err := runCmdBounded(
		350*time.Millisecond,
		nil,
		[]string{"GIT_OPTIONAL_LOCKS=0"},
		"git", "-C", dir, "-c", "core.fsmonitor=false", "status", "--porcelain=v2", "--branch",
	)
	if err != nil {
		// Timeout or transient error: fall back cleanly to zero-fork HEAD read.
		br, oid, det, _ := detectGitHeadZeroFork(root)
		if br == "" && oid == "" {
			return VCSInfo{}
		}
		return VCSInfo{Kind: "git", Branch: br, OID: oid, Detached: det, Worktree: wt}
	}

	info := VCSInfo{Kind: "git", Worktree: wt}
	for _, rawLine := range strings.Split(strings.ReplaceAll(string(out), "\r", ""), "\n") {
		switch {
		case strings.HasPrefix(rawLine, "# branch.oid "):
			f := strings.Fields(rawLine)
			if len(f) >= 3 {
				if len(f[2]) > 7 {
					info.OID = f[2][:7]
				} else {
					info.OID = f[2]
				}
			}
		case strings.HasPrefix(rawLine, "# branch.head "):
			head := strings.TrimPrefix(rawLine, "# branch.head ")
			if head == "(detached)" {
				info.Detached = true
			} else {
				info.Branch = head
			}
		case strings.HasPrefix(rawLine, "# branch.ab "):
			f := strings.Fields(rawLine)
			if len(f) >= 4 {
				info.Ahead, _ = strconv.Atoi(strings.TrimPrefix(f[2], "+"))
				info.Behind, _ = strconv.Atoi(strings.TrimPrefix(f[3], "-"))
			}
		case strings.HasPrefix(rawLine, "1 ") || strings.HasPrefix(rawLine, "2 "):
			f := strings.Fields(rawLine)
			if len(f) >= 2 && len(f[1]) >= 2 {
				if f[1][0] != '.' {
					info.Staged++
				}
				if f[1][1] != '.' {
					info.Modified++
				}
			}
		case strings.HasPrefix(rawLine, "u "):
			info.Conflicts++
		case strings.HasPrefix(rawLine, "? "):
			info.Untracked++
		}
	}

	if info.Branch == "" && !info.Detached {
		return VCSInfo{}
	}
	return info
}
