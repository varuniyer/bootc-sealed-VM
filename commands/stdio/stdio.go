// Package stdio holds what the commands that convert JSON on standard input into text on standard
// output share: standard input, standard output, the usage, and the exit status.
package stdio

import (
	"io"
	"os"
)

// Filter writes what convert returns for standard input to standard output. When convert fails,
// it writes failure to standard error and exits with status 1. With an argument count other
// than argumentCount, it writes usage to standard error and exits with status 2.
func Filter(argumentCount int, usage string, convert func(sourceText string) (string, bool), failure string) {
	if len(os.Args) != argumentCount+1 {
		os.Stderr.WriteString("usage: " + usage + "\n")
		os.Exit(2)
	}
	sourceText, err := io.ReadAll(os.Stdin)
	if err != nil {
		os.Exit(1)
	}
	convertedText, ok := convert(string(sourceText))
	if !ok {
		os.Stderr.WriteString(failure + "\n")
		os.Exit(1)
	}
	if _, err := os.Stdout.WriteString(convertedText); err != nil {
		os.Exit(1)
	}
}
