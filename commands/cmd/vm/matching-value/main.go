// Command matching-value prints standard input as bash's command substitution gives it when the
// whole value matches the pattern of the type, its first argument. Otherwise it names the key, its
// second argument, and the pattern.
package main

import (
	"io"
	"os"

	"commands"
)

func main() {
	sourceText, err := io.ReadAll(os.Stdin)
	pattern, known := "", false
	if len(os.Args) == 3 {
		pattern, known = commands.ValuePattern(os.Args[1])
	}
	if err != nil || !known {
		os.Stderr.WriteString("usage: matching-value hostname|email-address|hostname-list|mail-alias-domains|mta-sts-policy <key> < <value>\n")
		os.Exit(2)
	}
	value, ok := commands.MatchingValue(os.Args[1], string(sourceText))
	if !ok {
		os.Stderr.WriteString("The Parameter Store value of " + os.Args[2] + " does not match ^(" + pattern + ")$.\n")
		os.Exit(1)
	}
	os.Stdout.WriteString(value)
}
