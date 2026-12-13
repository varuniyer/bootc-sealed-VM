// Command pcr-policy-digest prints the PCR policy digest, in uppercase hexadecimal digits, of the one
// PCR policy that ukify wrote on standard input.
package main

import (
	"commands"
	"commands/stdio"
)

func main() {
	stdio.Filter(0, "pcr-policy-digest < pcr-policy.json", commands.PcrPolicyDigest, "pcr-policy-digest: standard input is no JSON object whose sha256 member holds one policy with a pol.")
}
