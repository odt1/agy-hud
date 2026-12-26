package main

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	// Hard ceiling well below agy's 5-second command timeout so agy-hud can never
	// trigger an inline Statusline Error banner in the session.
	globalHardTimeout = 2500 * time.Millisecond
	stdinReadTimeout  = 750 * time.Millisecond
	maxStdinBytes     = 4 * 1024 * 1024
)

func main() {
	mode := "statusline"
	if len(os.Args) > 1 {
		mode = strings.ToLower(strings.TrimSpace(os.Args[1]))
	}
	if mode == "--version" || mode == "-v" || mode == "version" {
		fmt.Println("agy-hud 1.0.0")
		return
	}

	// Absolute failsafe: terminate cleanly with exit 0 if anything unexpected stalls.
	timer := time.AfterFunc(globalHardTimeout, func() {
		os.Exit(0)
	})
	defer timer.Stop()

	raw := readStdinBounded(stdinReadTimeout)
	if len(strings.TrimSpace(string(raw))) == 0 {
		return
	}

	stDir := stateDir()
	p, err := parsePayload(raw)
	if err != nil {
		if mode == "statusline" {
			logParseError(stDir, len(raw), err)
		}
		return
	}

	switch mode {
	case "statusline", "status":
		out := renderStatusline(p, raw, stDir)
		if out != "" {
			_, _ = os.Stdout.WriteString(out)
		}
	case "title":
		out := renderTitle(p, stDir)
		if out != "" {
			_, _ = os.Stdout.WriteString(out + "\n")
		}
	default:
		// Unknown subcommand: exit cleanly so agy never displays an error card.
		return
	}
}

func readStdinBounded(limit time.Duration) []byte {
	ch := make(chan []byte, 1)
	go func() {
		lr := io.LimitReader(os.Stdin, maxStdinBytes)
		b, _ := io.ReadAll(lr)
		ch <- b
	}()
	select {
	case b := <-ch:
		return b
	case <-time.After(limit):
		return nil
	}
}

func stateDir() string {
	tmp := os.Getenv("TMP")
	if tmp == "" {
		tmp = os.Getenv("TEMP")
	}
	if tmp == "" {
		tmp = os.TempDir()
	}
	return filepath.Join(tmp, "agy-statusline")
}

func userHome() string {
	if h := os.Getenv("USERPROFILE"); h != "" {
		return h
	}
	if h, err := os.UserHomeDir(); err == nil && h != "" {
		return h
	}
	return os.Getenv("HOME")
}

func sanitizeID(s string) string {
	if s == "" {
		return ""
	}
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '_' || c == '-' {
			b.WriteByte(c)
		}
	}
	return b.String()
}

func logParseError(stDir string, nBytes int, err error) {
	_ = os.MkdirAll(stDir, 0o755)
	msg := strings.NewReplacer("\r", "", "\n", " ").Replace(err.Error())
	line := fmt.Sprintf("%s bytes=%d err=%s\n", time.Now().Format("2006-01-02 15:04:05"), nBytes, msg)
	f, ferr := os.OpenFile(filepath.Join(stDir, "errors.log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if ferr != nil {
		return
	}
	_, _ = f.WriteString(line)
	_ = f.Close()
}

// writeFileAtomic writes via a unique temp file and retries Rename briefly to
// tolerate Windows sharing violations when concurrent agy-hud instances read path.
func writeFileAtomic(path string, data []byte) {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return
	}
	f, err := os.CreateTemp(dir, filepath.Base(path)+".*.tmp")
	if err != nil {
		return
	}
	tmp := f.Name()
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		_ = os.Remove(tmp)
		return
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmp)
		return
	}
	for attempt := 0; attempt < 4; attempt++ {
		if err := os.Rename(tmp, path); err == nil {
			return
		}
		time.Sleep(time.Duration(5*(attempt+1)) * time.Millisecond)
	}
	_ = os.Remove(tmp)
}
