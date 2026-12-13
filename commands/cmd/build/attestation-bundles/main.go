// Command attestation-bundles prints the bundle of each attestation in GitHub's attestations answer on
// standard input, one compact JSON value on each line.
package main

import (
	"commands"
	"commands/stdio"
)

func main() {
	stdio.Filter(0, "attestation-bundles < <attestations>", commands.AttestationBundles, "attestation-bundles: standard input is no JSON object whose attestations each have a bundle.")
}
