// Command member-text prints the text of its argument's member in the JSON object on standard input.
package main

import (
	"os"

	"commands"
	"commands/stdio"
)

func main() {
	stdio.Filter(1, "member-text <key> < <object>", func(sourceText string) (string, bool) { return commands.MemberText(sourceText, os.Args[1]) }, "member-text: standard input is no JSON object with a string member of that name.")
}
