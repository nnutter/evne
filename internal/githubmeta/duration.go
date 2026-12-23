package githubmeta

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

const day = 24 * time.Hour

// ParseDuration parses a minimum-age duration such as "7d", "24h", "0", or "0d".
// Negative durations are rejected.
func ParseDuration(raw string) (time.Duration, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return 0, fmt.Errorf("duration cannot be empty")
	}
	if s == "0" {
		return 0, nil
	}
	if strings.HasPrefix(s, "-") {
		return 0, fmt.Errorf("duration %q cannot be negative", raw)
	}
	if daysStr, ok := strings.CutSuffix(s, "d"); ok {
		return parseDays(daysStr, raw)
	}
	d, err := time.ParseDuration(s)
	if err != nil {
		return 0, fmt.Errorf("invalid duration %q: %w", raw, err)
	}
	if d < 0 {
		return 0, fmt.Errorf("duration %q cannot be negative", raw)
	}
	return d, nil
}

func parseDays(daysStr, raw string) (time.Duration, error) {
	if daysStr == "" {
		return 0, fmt.Errorf("invalid duration %q", raw)
	}
	n, err := strconv.Atoi(daysStr)
	if err != nil {
		return 0, fmt.Errorf("invalid duration %q: %w", raw, err)
	}
	if n < 0 {
		return 0, fmt.Errorf("duration %q cannot be negative", raw)
	}
	return time.Duration(n) * day, nil
}

// FormatAge formats a non-negative duration into a compact human-readable age
// such as "7d", "5h", "12m", or "0s".
func FormatAge(d time.Duration) string {
	if d <= 0 {
		return "0s"
	}
	if d >= day {
		return strconv.Itoa(int(d/day)) + "d"
	}
	if d >= time.Hour {
		return strconv.Itoa(int(d/time.Hour)) + "h"
	}
	if d >= time.Minute {
		return strconv.Itoa(int(d/time.Minute)) + "m"
	}
	return strconv.Itoa(int(d/time.Second)) + "s"
}
