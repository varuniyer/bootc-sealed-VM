// Package prompt reads what the operator types on /dev/tty, with echo off while the operator types a
// secret or password.
package prompt

import (
	"unicode/utf8"
	"vm-resources/machine"
)

// readLine returns the first non-empty line of UTF-8 typed after label, echoed when echo is set. A
// password must hold printable ASCII alone, which SASLprep leaves unchanged before SCRAM, and a bcrypt
// one at most the 72 bytes that bcrypt hashes. It prints why it refuses a line and asks again.
func readLine(label string, echo bool, password bool, bcrypt bool) (string, string) {
	for {
		line, failure := machine.ReadTerminalLine(label, echo)
		if failure != "" {
			return "", failure
		}
		reason := ""
		// pending-secrets holds a secret as a JSON string, whose reader refuses text that is no UTF-8.
		if !utf8.ValidString(line) {
			reason = "The line is no UTF-8 text."
		}
		if reason == "" && bcrypt && len(line) > 72 {
			reason = "The password holds more than 72 bytes."
		}
		for i := 0; i < len(line) && reason == "" && password; i++ {
			if line[i] < 0x20 || line[i] > 0x7e {
				reason = "The password holds a character outside printable ASCII."
			}
		}
		if line != "" && reason == "" {
			return line, ""
		}
		if reason != "" {
			machine.WriteTerminal(reason)
		}
	}
}

// ReadSecret returns a secret typed without echo.
func ReadSecret(label string) (string, string) {
	return readLine(label, false, false, false)
}

// ReadPassword returns a password typed without echo, which holds printable ASCII alone.
func ReadPassword(label string) (string, string) {
	return readLine(label, false, true, false)
}

// ReadBcryptPassword returns a password typed without echo, which holds printable ASCII alone and
// at most the 72 bytes that bcrypt hashes.
func ReadBcryptPassword(label string) (string, string) {
	return readLine(label, false, true, true)
}

func ReadLine(label string) (string, string) {
	return readLine(label, true, false, false)
}
