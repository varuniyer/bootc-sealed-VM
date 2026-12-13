// Command store-pending-secrets stores each pending secret of the JSON object on standard input in
// the secret store's directory, its argument.
package main

import (
	"io"
	"os"

	"commands"
)

func main() {
	pending, err := io.ReadAll(os.Stdin)
	if err != nil || len(os.Args) != 2 {
		os.Stderr.WriteString("usage: store-pending-secrets <directory> < <pending secrets>\n")
		os.Exit(2)
	}
	if !commands.StorePendingSecrets(os.Args[1], string(pending)) {
		os.Exit(1)
	}
}
