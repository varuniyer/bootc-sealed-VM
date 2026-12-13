// Command stalwart-plan prints Stalwart's settings for the domain, the mail alias domains, the ACME
// email, the DKIM selector, the mail user, and the tunnel name, its six arguments after an optional
// --without-acme, with the mail password hash that it reads from standard input.
package main

import (
	"io"
	"os"

	"commands"
)

func main() {
	arguments := os.Args[1:]
	acme := len(arguments) == 0 || arguments[0] != "--without-acme"
	if !acme {
		arguments = arguments[1:]
	}
	hash, err := io.ReadAll(os.Stdin)
	if err != nil || len(arguments) != 6 {
		os.Stderr.WriteString("usage: stalwart-plan [--without-acme] <domain> <mail alias domains> <ACME email> <DKIM selector> <mail user> <tunnel name> < <mail password hash>\n")
		os.Exit(2)
	}
	plan, ok := commands.StalwartPlan(acme, arguments[0], arguments[1], arguments[2], arguments[3], arguments[4], arguments[5], string(hash))
	if !ok {
		os.Stderr.WriteString("stalwart-plan: each argument and the hash must be printable ASCII.\n")
		os.Exit(1)
	}
	os.Stdout.WriteString(plan)
}
