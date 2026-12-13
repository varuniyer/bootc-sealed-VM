// Command ecr-auth prints the auth.json that logs in to the registry of ECR's GetAuthorizationToken
// answer on standard input.
package main

import (
	"commands"
	"commands/stdio"
)

func main() {
	stdio.Filter(0, "ecr-auth < <GetAuthorizationToken answer>", commands.EcrAuth, "ecr-auth: standard input is no JSON object whose first authorizationData item holds a proxyEndpoint and an authorizationToken.")
}
