// Command fetch-parameter prints the value that the vm-resources commands set in Parameter Store
// under its argument, a key, and with the empty key each key on a line of its own.
package main

import (
	"os"

	"commands"
)

func main() {
	if len(os.Args) != 2 {
		os.Stderr.WriteString("usage: fetch-parameter <key>\n")
		os.Exit(2)
	}
	if !commands.FetchParameter(os.Args[1]) {
		os.Exit(1)
	}
}
