// Command script-utils runs the command that its first argument names, with the arguments after it.
package main

import (
	"os"
	"strconv"

	"commands"
	"commands/stdio"
)

func main() {
	if len(os.Args) < 2 {
		stdio.ExitUsage("script-utils <command> [argument ...]")
	}
	arguments := os.Args[2:]
	run, known := map[string]func(){
		"attestation-bundles": func() {
			stdio.Filter(arguments, 0, "script-utils attestation-bundles < <attestations>", commands.AttestationBundles, "attestation-bundles: standard input is no JSON object whose attestations each have a bundle.")
		},
		"member-text": func() {
			stdio.Filter(arguments, 1, "script-utils member-text <key> < <object>", func(sourceText string) (string, bool) { return commands.MemberText(sourceText, arguments[0]) }, "member-text: standard input is no JSON object with a string member of that name.")
		},
		"module-blocklist": func() {
			if len(arguments) != 2 {
				stdio.ExitUsage("script-utils module-blocklist <kernel modules directory> <modules-load.d directory>")
			}
			blocklist, ok := commands.ModuleBlocklist(arguments[0], arguments[1])
			if !ok {
				os.Exit(1)
			}
			os.Stdout.WriteString(blocklist)
		},
		"pcr-policy-digest": func() {
			stdio.Filter(arguments, 0, "script-utils pcr-policy-digest < pcr-policy.json", commands.PcrPolicyDigest, "pcr-policy-digest: standard input is no JSON object whose sha256 member holds one policy with a pol.")
		},
		"pcr-signature": func() {
			stdio.Filter(arguments, 1, "script-utils pcr-signature <signature> < pcr-policy.json", func(sourceText string) (string, bool) { return commands.PcrSignature(sourceText, arguments[0]) }, "pcr-signature: standard input is no JSON object whose sha256 member's first item is an object, or the signature is not printable ASCII.")
		},
		"rawhide-release": func() {
			stdio.Filter(arguments, 0, "script-utils rawhide-release < <Bodhi releases>", commands.RawhideRelease, "rawhide-release: standard input holds no FEDORA release of the rawhide branch whose version is an integer.")
		},
		"setting-assignments": func() {
			stdio.Filter(arguments, 0, "script-utils setting-assignments < settings.json", commands.SettingAssignments, "setting-assignments: standard input is no JSON object of uppercase names to strings, integers, and arrays of strings.")
		},
		"aws-credentials": func() {
			stdio.Filter(arguments, 0, "script-utils aws-credentials < <IMDS credentials>", commands.AwsCredentials, "aws-credentials: standard input is no JSON object whose AccessKeyId, SecretAccessKey, and Token are printable ASCII without a quotation mark or a backslash.")
		},
		"ecr-auth": func() {
			stdio.Filter(arguments, 0, "script-utils ecr-auth < <GetAuthorizationToken answer>", commands.EcrAuth, "ecr-auth: standard input is no JSON object whose first authorizationData item holds a proxyEndpoint and an authorizationToken.")
		},
		"fetch-parameter": func() {
			if len(arguments) != 1 {
				stdio.ExitUsage("script-utils fetch-parameter <key>")
			}
			if !commands.FetchParameter(arguments[0]) {
				os.Exit(1)
			}
		},
		"matching-value": func() {
			const usage = "script-utils matching-value <pattern name> <key> < <value>"
			const argumentCount = 2
			// failure is set only when len(arguments) == argumentCount, the one case in which Filter reads it.
			var pattern, failure string
			if len(arguments) == argumentCount {
				var known bool
				pattern, known = commands.ValuePattern(arguments[0])
				if !known {
					os.Stderr.WriteString("script-utils matching-value names the unknown pattern name " + strconv.Quote(arguments[0]) + ".\n")
					stdio.ExitUsage(usage)
				}
				failure = "The Parameter Store value of " + arguments[1] + " must match ^(" + pattern + ")$."
			}
			stdio.Filter(arguments, argumentCount, usage, func(sourceText string) (string, bool) {
				return commands.MatchingValue(pattern, sourceText)
			}, failure)
		},
		"store-pending-secrets": func() {
			stdio.FilterLogged(arguments, 1, "script-utils store-pending-secrets <directory> < <pending secrets>", func(pending string) (string, bool) {
				return "", commands.StorePendingSecrets(arguments[0], pending)
			})
		},
	}[os.Args[1]]
	if !known {
		os.Stderr.WriteString("script-utils has no command " + os.Args[1] + ".\n")
		os.Exit(2)
	}
	run()
}
