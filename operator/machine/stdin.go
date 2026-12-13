package machine

import (
	"bufio"
	"errors"
	"io"
	"os"
	"strings"
)

// stdinLines reads standard input for ReadStdinLine, which keeps what it read past a line for the
// next call.
var stdinLines = bufio.NewReader(os.Stdin)

// ReadStdinLine returns the next line of standard input without its newline, or what remains at
// the end of the input, and fails when the read does.
func ReadStdinLine() (string, bool) {
	line, err := stdinLines.ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return "", false
	}
	return strings.TrimSuffix(line, "\n"), true
}
