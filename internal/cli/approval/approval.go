// Package approval provides interactive yes/no confirmation prompts that fail
// closed when stdin is not a terminal.
package approval

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
)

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
