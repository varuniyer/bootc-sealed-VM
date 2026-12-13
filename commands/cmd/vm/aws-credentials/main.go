// Command aws-credentials prints curl's configuration lines that sign a request with the role credentials
// that IMDS answers on standard input.
package main

import (
	"commands"
	"commands/stdio"
)

func main() {
	stdio.Filter(0, "aws-credentials < <IMDS credentials>", commands.AwsCredentials, "aws-credentials: standard input is no JSON object whose AccessKeyId, SecretAccessKey, and Token are printable ASCII without a quotation mark or a backslash.")
}
