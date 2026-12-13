// Command pcr-signature prints the PCR policy that ukify wrote on standard input with its signature
// replaced by its argument.
package main

import (
	"os"

	"commands"
	"commands/stdio"
)

func main() {
	stdio.Filter(1, "pcr-signature <signature> < pcr-policy.json", func(sourceText string) (string, bool) { return commands.PcrSignature(sourceText, os.Args[1]) }, "pcr-signature: standard input is no JSON object whose sha256 member's first item is an object, or the signature is not printable ASCII.")
}
