// Package stdio writes a command's usage line and exits.
package stdio

import "os"

func ExitUsage(usage string) {
	os.Stderr.WriteString("usage: " + usage + "\n")
	os.Exit(2)
}
