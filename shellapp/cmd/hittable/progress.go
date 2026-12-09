package main

import (
	"bufio"
	"fmt"
	"os"
	"strings"
	"time"
)

// confirm asks a yes/no question. A non-interactive stdin answers no, so a
// script that pipes into this never starts a download by accident.
func confirm(q string) bool {
	if !isTTY(os.Stdin) {
		return false
	}
	fmt.Fprintf(os.Stderr, "%s [y/N] ", q)
	line, err := bufio.NewReader(os.Stdin).ReadString('\n')
	if err != nil {
		return false
	}
	switch strings.ToLower(strings.TrimSpace(line)) {
	case "y", "yes":
		return true
	}
	return false
}

func isTTY(f *os.File) bool {
	fi, err := f.Stat()
	return err == nil && fi.Mode()&os.ModeCharDevice != 0
}

// progressBar redraws in place on a terminal and prints one line per 10% when
// piped. `hittable update` is often run in the app's own integrated terminal,
// which is a real PTY, so the in-place bar works there too.
type progressBar struct {
	tty      bool
	last     time.Time
	lastPct  int
	label    string
	started  time.Time
	anyPrint bool
}

func newProgressBar() *progressBar {
	return &progressBar{tty: isTTY(os.Stderr), lastPct: -1}
}

func (b *progressBar) update(label string, done, total int64) {
	if label != b.label {
		if b.anyPrint && b.tty {
			fmt.Fprintln(os.Stderr)
		}
		b.label, b.started, b.lastPct = label, time.Now(), -1
	}
	if total <= 0 {
		return
	}
	pct := int(done * 100 / total)
	if b.tty {
		if time.Since(b.last) < 100*time.Millisecond && done < total {
			return
		}
		b.last = time.Now()
		const w = 24
		filled := pct * w / 100
		bar := strings.Repeat("█", filled) + strings.Repeat("░", w-filled)
		fmt.Fprintf(os.Stderr, "\r  %-22s %9s / %-9s %3d%% ▕%s▏ %s",
			truncate(label, 22), humanBytes(done), humanBytes(total), pct, bar, b.rate(done))
		b.anyPrint = true
		return
	}
	if pct/10 != b.lastPct/10 || done == total {
		fmt.Fprintf(os.Stderr, "  %s %d%% (%s / %s)\n", label, pct, humanBytes(done), humanBytes(total))
		b.anyPrint = true
	}
	b.lastPct = pct
}

func (b *progressBar) rate(done int64) string {
	el := time.Since(b.started).Seconds()
	if el < 0.5 || done == 0 {
		return ""
	}
	bps := float64(done) / el
	return fmt.Sprintf("%s/s", humanBytes(int64(bps)))
}

func (b *progressBar) done() {
	if b.anyPrint && b.tty {
		fmt.Fprintln(os.Stderr)
	}
}

func humanBytes(n int64) string {
	switch {
	case n < 0:
		return "—"
	case n < 1000:
		return fmt.Sprintf("%d B", n)
	case n < 1000*1000:
		return fmt.Sprintf("%.0f KB", float64(n)/1000)
	case n < 1000*1000*1000:
		return fmt.Sprintf("%.0f MB", float64(n)/1e6)
	default:
		return fmt.Sprintf("%.2f GB", float64(n)/1e9)
	}
}

func truncate(s string, n int) string {
	s = strings.TrimSpace(strings.ReplaceAll(s, "\n", " "))
	if len(s) <= n {
		return s
	}
	if n <= 1 {
		return s[:n]
	}
	return s[:n-1] + "…"
}
