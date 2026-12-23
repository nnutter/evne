// Package approval provides interactive yes/no confirmation prompts that fail
// closed when stdin is not a terminal.
package approval

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/nnutter/evne/internal/skills"
)

const maxDisplayedFiles = 20

// ErrNonInteractive indicates stdin is not a terminal so interactive approval
// cannot be collected.
var ErrNonInteractive = errors.New("interactive approval required but stdin is not a terminal")

// Confirm writes prompt followed by "[y/N] " to out and reads a single line
// from in. Only "y" or "yes" (case-insensitive) returns true. Non-TTY *os.File
// inputs fail closed with ErrNonInteractive.
func Confirm(in io.Reader, out io.Writer, prompt string) (bool, error) {
	if isNonInteractiveFile(in) {
		return false, ErrNonInteractive
	}
	if _, err := fmt.Fprintf(out, "%s [y/N] ", prompt); err != nil {
		return false, fmt.Errorf("write approval prompt: %w", err)
	}
	line, err := readLine(in)
	if err != nil {
		return false, fmt.Errorf("read approval response: %w", err)
	}
	answer := strings.ToLower(strings.TrimSpace(line))
	if answer == "y" {
		return true, nil
	}
	return answer == "yes", nil
}

// ConfirmNonGitHub prompts the user to approve operating on a non-GitHub source.
func ConfirmNonGitHub(in io.Reader, out io.Writer, sourceLabel, sourceURL, action string) (bool, error) {
	prompt := fmt.Sprintf(
		"Non-GitHub source %q (%s) cannot enforce server-side delay. Approve %s?",
		sourceLabel,
		sourceURL,
		action,
	)
	return Confirm(in, out, prompt)
}

// ConfirmExtraFiles prints a summary of non-SKILL.md file changes and prompts
// the user to approve them.
func ConfirmExtraFiles(in io.Reader, out io.Writer, req skills.ExtraFilesRequest) (bool, error) {
	if isNonInteractiveFile(in) {
		return false, ErrNonInteractive
	}
	if err := writeExtraFilesSummary(out, req); err != nil {
		return false, err
	}
	return Confirm(in, out, "Approve these file changes?")
}

func writeExtraFilesSummary(out io.Writer, req skills.ExtraFilesRequest) error {
	if _, err := fmt.Fprintf(out, "Skill %q (%s) wants to %s non-SKILL.md files:\n", req.SkillName, req.Source, req.Action); err != nil {
		return fmt.Errorf("write extra files prompt: %w", err)
	}
	limit := min(len(req.Changes), maxDisplayedFiles)
	for i := range limit {
		if _, err := fmt.Fprintf(out, "  %s\n", formatExtraFileChange(req.Changes[i])); err != nil {
			return fmt.Errorf("write extra files prompt: %w", err)
		}
	}
	if len(req.Changes) > maxDisplayedFiles {
		if _, err := fmt.Fprintf(out, "  ... and %d more file(s)\n", len(req.Changes)-maxDisplayedFiles); err != nil {
			return fmt.Errorf("write extra files prompt: %w", err)
		}
	}
	return nil
}

func formatExtraFileChange(ch skills.ExtraFileChange) string {
	prefix := "~"
	switch ch.Kind {
	case skills.FileAdded:
		prefix = "+"
	case skills.FileRemoved:
		prefix = "-"
	}
	var notes []string
	if ch.IsSymlink {
		notes = append(notes, fmt.Sprintf("symlink -> %s", ch.SymlinkTarget))
	} else {
		notes = append(notes, fmt.Sprintf("%d B", ch.Size))
		if ch.Executable {
			notes = append(notes, "exec")
		}
	}
	return fmt.Sprintf("%s %s (%s)", prefix, ch.RelPath, strings.Join(notes, ", "))
}

func isNonInteractiveFile(r io.Reader) bool {
	f, ok := r.(*os.File)
	if !ok {
		return false
	}
	fi, err := f.Stat()
	if err != nil {
		return true
	}
	return fi.Mode()&os.ModeCharDevice == 0
}

// readLine reads up to and including the next '\n' without buffering ahead so
// sequential prompts sharing one io.Reader do not consume later answers.
func readLine(r io.Reader) (string, error) {
	var b strings.Builder
	var buf [1]byte
	for {
		n, err := r.Read(buf[:])
		if n > 0 {
			if buf[0] == '\n' {
				return b.String(), nil
			}
			b.WriteByte(buf[0])
		}
		if err != nil {
			if errors.Is(err, io.EOF) {
				return b.String(), nil
			}
			return "", err
		}
	}
}
