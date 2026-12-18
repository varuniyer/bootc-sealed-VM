// Package stdio holds what the commands that convert JSON on standard input into text on standard
// output share: standard input, standard output, the usage, and the exit status.
package stdio

import (
	"io"
	"os"
)

func ExitUsage(usage string) {
	os.Stderr.WriteString("usage: " + usage + "\n")
	os.Exit(2)
}

// Filter writes what convert returns for standard input to standard output. When convert fails,
// it writes failure to standard error and exits with status 1. A count of arguments other than
// argumentCount makes it call ExitUsage.
func Filter(arguments []string, argumentCount int, usage string, convert func(sourceText string) (string, bool), failure string) {
	convertStandardInput(arguments, argumentCount, usage, convert, func() { os.Stderr.WriteString(failure + "\n") })
}

// FilterLogged is Filter for a conversion that logs its own failure.
func FilterLogged(arguments []string, argumentCount int, usage string, convert func(sourceText string) (string, bool)) {
	convertStandardInput(arguments, argumentCount, usage, convert, func() {})
}

func convertStandardInput(arguments []string, argumentCount int, usage string, convert func(sourceText string) (string, bool), logFailure func()) {
	if len(arguments) != argumentCount {
		ExitUsage(usage)
	}
	sourceText, err := io.ReadAll(os.Stdin)
	if err != nil {
		os.Exit(1)
	}
	convertedText, ok := convert(string(sourceText))
	if !ok {
		logFailure()
		os.Exit(1)
	}
	if _, err := os.Stdout.WriteString(convertedText); err != nil {
		os.Exit(1)
	}
}
