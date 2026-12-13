// Command script-utils runs the command that its first argument names, with the arguments after it.
package main

import (
	"io"
	"os"

	"commands"
	"commands/stdio"
)

func main() {
	if len(os.Args) < 2 {
		os.Stderr.WriteString("usage: script-utils <command> [argument ...]\n")
		os.Exit(2)
	}
	run, known := map[string]func(){
		"attestation-bundles": func() {
			stdio.Filter(0, "script-utils attestation-bundles < <attestations>", commands.AttestationBundles, "attestation-bundles: standard input is no JSON object whose attestations each have a bundle.")
		},
		"member-text": func() {
			stdio.Filter(1, "script-utils member-text <key> < <object>", func(sourceText string) (string, bool) { return commands.MemberText(sourceText, os.Args[1]) }, "member-text: standard input is no JSON object with a string member of that name.")
		},
		"pcr-policy-digest": func() {
			stdio.Filter(0, "script-utils pcr-policy-digest < pcr-policy.json", commands.PcrPolicyDigest, "pcr-policy-digest: standard input is no JSON object whose sha256 member holds one policy with a pol.")
		},
		"pcr-signature": func() {
			stdio.Filter(1, "script-utils pcr-signature <signature> < pcr-policy.json", func(sourceText string) (string, bool) { return commands.PcrSignature(sourceText, os.Args[1]) }, "pcr-signature: standard input is no JSON object whose sha256 member's first item is an object, or the signature is not printable ASCII.")
		},
		"plan-differences": func() {
			if len(os.Args) != 3 {
				os.Stderr.WriteString("usage: script-utils plan-differences <plan> <snapshot>\n")
				os.Exit(2)
			}
			plan, err1 := os.ReadFile(os.Args[1])
			snapshot, err2 := os.ReadFile(os.Args[2])
			if err1 != nil || err2 != nil {
				os.Stderr.WriteString("plan-differences: the plan or the snapshot cannot be read.\n")
				os.Exit(1)
			}
			differences, ok := commands.PlanDifferences(string(plan), string(snapshot))
			if !ok {
				os.Stderr.WriteString("plan-differences: the plan or the snapshot is no sequence of Stalwart operations.\n")
				os.Exit(1)
			}
			os.Stdout.WriteString(differences)
		},
		"planned-objects": func() {
			stdio.Filter(0, "script-utils planned-objects < <plan>", commands.PlannedObjects, "planned-objects: standard input is no sequence of JSON objects with an @type and an object.")
		},
		"rawhide-release": func() {
			stdio.Filter(0, "script-utils rawhide-release < <Bodhi releases>", commands.RawhideRelease, "rawhide-release: standard input holds no FEDORA release of the rawhide branch whose version is an integer.")
		},
		"setting-assignments": func() {
			stdio.Filter(0, "script-utils setting-assignments < settings.json", commands.SettingAssignments, "setting-assignments: standard input is no JSON object of uppercase names to strings, integers, and arrays of strings.")
		},
		"aws-credentials": func() {
			stdio.Filter(0, "script-utils aws-credentials < <IMDS credentials>", commands.AwsCredentials, "aws-credentials: standard input is no JSON object whose AccessKeyId, SecretAccessKey, and Token are printable ASCII without a quotation mark or a backslash.")
		},
		"device-preshared-keys": func() {
			devices, err := io.ReadAll(os.Stdin)
			if err != nil || len(os.Args) != 2 {
				os.Stderr.WriteString("usage: script-utils device-preshared-keys <directory> < <wireguard-devices>\n")
				os.Exit(2)
			}
			keys, ok := commands.DevicePresharedKeys(os.Args[1], string(devices))
			if !ok {
				os.Exit(1)
			}
			os.Stdout.WriteString(keys)
		},
		"ecr-auth": func() {
			stdio.Filter(0, "script-utils ecr-auth < <GetAuthorizationToken answer>", commands.EcrAuth, "ecr-auth: standard input is no JSON object whose first authorizationData item holds a proxyEndpoint and an authorizationToken.")
		},
		"fetch-parameter": func() {
			if len(os.Args) != 2 {
				os.Stderr.WriteString("usage: script-utils fetch-parameter <key>\n")
				os.Exit(2)
			}
			if !commands.FetchParameter(os.Args[1]) {
				os.Exit(1)
			}
		},
		"matching-value": func() {
			sourceText, err := io.ReadAll(os.Stdin)
			pattern, known := "", false
			if len(os.Args) == 3 {
				pattern, known = commands.ValuePattern(os.Args[1])
			}
			if err != nil || !known {
				os.Stderr.WriteString("usage: script-utils matching-value hostname|email-address|hostname-list|mail-alias-domains|mta-sts-policy <key> < <value>\n")
				os.Exit(2)
			}
			value, ok := commands.MatchingValue(os.Args[1], string(sourceText))
			if !ok {
				os.Stderr.WriteString("The Parameter Store value of " + os.Args[2] + " does not match ^(" + pattern + ")$.\n")
				os.Exit(1)
			}
			os.Stdout.WriteString(value)
		},
		"stalwart-plan": func() {
			arguments := os.Args[1:]
			acme := len(arguments) == 0 || arguments[0] != "--without-acme"
			if !acme {
				arguments = arguments[1:]
			}
			hash, err := io.ReadAll(os.Stdin)
			if err != nil || len(arguments) != 6 {
				os.Stderr.WriteString("usage: script-utils stalwart-plan [--without-acme] <domain> <mail alias domains> <ACME email> <DKIM selector> <mail user> <tunnel name> < <mail password hash>\n")
				os.Exit(2)
			}
			plan, ok := commands.StalwartPlan(acme, arguments[0], arguments[1], arguments[2], arguments[3], arguments[4], arguments[5], string(hash))
			if !ok {
				os.Stderr.WriteString("stalwart-plan: each argument and the hash must be printable ASCII.\n")
				os.Exit(1)
			}
			os.Stdout.WriteString(plan)
		},
		"store-pending-secrets": func() {
			pending, err := io.ReadAll(os.Stdin)
			if err != nil || len(os.Args) != 2 {
				os.Stderr.WriteString("usage: script-utils store-pending-secrets <directory> < <pending secrets>\n")
				os.Exit(2)
			}
			if !commands.StorePendingSecrets(os.Args[1], string(pending)) {
				os.Exit(1)
			}
		},
	}[os.Args[1]]
	if !known {
		os.Stderr.WriteString("script-utils has no command " + os.Args[1] + ".\n")
		os.Exit(2)
	}
	os.Args = os.Args[1:]
	run()
}
