package diff

import (
	"fmt"
	"io"
	"os"
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/colorprofile"
)

const (
	colorAuto   = "auto"
	colorAlways = "always"
	colorNever  = "never"
)

func validateColorMode(mode string) error {
	switch mode {
	case colorAuto, colorAlways, colorNever:
		return nil
	default:
		return fmt.Errorf("invalid --color value %q: expected auto, always, or never", mode)
	}
}

func writeDiff(w io.Writer, raw, colorMode string) {
	switch colorMode {
	case colorNever:
		_, _ = fmt.Fprint(w, raw)
	case colorAlways:
		_, _ = fmt.Fprint(w, colorizeDiff(raw))
	default:
		cw := colorprofile.NewWriter(w, os.Environ())
		_, _ = fmt.Fprint(cw, colorizeDiff(raw))
	}
}

func colorizeDiff(raw string) string {
	headerStyle := lipgloss.NewStyle().Bold(true)
	hunkStyle := lipgloss.NewStyle().Foreground(lipgloss.Cyan)
	addStyle := lipgloss.NewStyle().Foreground(lipgloss.Green)
	delStyle := lipgloss.NewStyle().Foreground(lipgloss.Red)

	var b strings.Builder
	b.Grow(len(raw))
	for line := range strings.Lines(raw) {
		body, hasNL := strings.CutSuffix(line, "\n")
		styled := styleDiffLine(body, headerStyle, hunkStyle, addStyle, delStyle)
		b.WriteString(styled)
		if hasNL {
			b.WriteByte('\n')
		}
	}
	return b.String()
}

func styleDiffLine(line string, headerStyle, hunkStyle, addStyle, delStyle lipgloss.Style) string {
	switch {
	case isDiffHeader(line):
		return headerStyle.Render(line)
	case strings.HasPrefix(line, "@@"):
		return hunkStyle.Render(line)
	case strings.HasPrefix(line, "+"):
		return addStyle.Render(line)
	case strings.HasPrefix(line, "-"):
		return delStyle.Render(line)
	default:
		return line
	}
}

func isDiffHeader(line string) bool {
	if strings.HasPrefix(line, "diff --git ") {
		return true
	}
	if strings.HasPrefix(line, "--- ") {
		return true
	}
	return strings.HasPrefix(line, "+++ ")
}
