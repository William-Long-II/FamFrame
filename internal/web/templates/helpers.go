package templates

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

func formatInt(v int) string {
	return strconv.Itoa(v)
}

func joinLines(items []string) string {
	return strings.Join(items, "\n")
}

// shortTime formats a time cleanly for compact calendar pills (e.g. "10a", "10:30a", "4p").
func shortTime(t time.Time) string {
	suffix := "a"
	if t.Hour() >= 12 {
		suffix = "p"
	}
	h := t.Hour() % 12
	if h == 0 {
		h = 12
	}
	if t.Minute() == 0 {
		return fmt.Sprintf("%d%s", h, suffix)
	}
	return fmt.Sprintf("%d:%02d%s", h, t.Minute(), suffix)
}

func progressPct(done, total int) string {
	if total <= 0 {
		return "0%"
	}
	pct := (done * 100) / total
	if pct > 100 {
		pct = 100
	}
	return fmt.Sprintf("%d%%", pct)
}
