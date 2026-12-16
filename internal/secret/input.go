package secret

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"golang.org/x/term"
)

// ReadLine never falls back to echoing input when terminal setup fails.
// Read just one line from a pipe, preserving a following confirmation.
func ReadLine(in *os.File) (string, error) {
	fi, err := in.Stat()
	if err != nil {
		return "", err
	}
	if fi.Mode()&os.ModeCharDevice != 0 {
		b, err := term.ReadPassword(int(in.Fd()))
		fmt.Fprintln(os.Stderr)
		if err != nil {
			return "", err
		}
		defer clear(b)
		return string(b), nil
	}
	var b strings.Builder
	var ch [1]byte
	for b.Len() <= 16<<10 {
		_, err := io.ReadFull(in, ch[:])
		if err == io.EOF && b.Len() > 0 || err == nil && ch[0] == '\n' {
			return strings.TrimSuffix(b.String(), "\r"), nil
		}
		if err != nil {
			return "", err
		}
		b.WriteByte(ch[0])
	}
	return "", errors.New("secret input too long")
}
