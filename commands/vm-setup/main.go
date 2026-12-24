// Command vm-setup sets up the part of the VM that the command in its first argument names: the
// image at its build, and /var, its directories, and the clock at each boot.
package main

import (
	"errors"
	"os"
	"strings"
)

func main() {
	// Each command takes the number of arguments that it states, where -1 is one or more. usage is the command's name
	// and then its arguments.
	commands := []struct {
		usage         string
		argumentCount int
		run           func(arguments []string) error
	}{
		{"enable-phc", 0, func([]string) error { return enablePHC() }},
		{"image", 0, func([]string) error { return setUpImage() }},
		{"rootfs-image", 0, func([]string) error { return setUpRootfs() }},
		{"repart-var", 0, func([]string) error { return repartVar() }},
		{"unlock-var", 0, func([]string) error { return unlockVar() }},
		{"var-directories", 0, func([]string) error { return makeVarDirectories() }},
		{"load-policy", 0, func([]string) error { return errorUnless(loadPolicy()) }},
		{"load-modules <directory>", 1, func(arguments []string) error { return errorUnless(loadModules(arguments[0])) }},
		{"relabel <directory> ...", -1, func(arguments []string) error { return errorUnless(relabelTrees(arguments...)) }},
		{"set-sysctls <name>=<value> ...", -1, func(arguments []string) error { return errorUnless(setSysctls(arguments)) }},
		{"link-up <interface>", 1, func(arguments []string) error { return errorUnless(linkUp(arguments[0])) }},
	}
	var usages []string
	for _, command := range commands {
		usages = append(usages, command.usage)
		name, _, _ := strings.Cut(command.usage, " ")
		if len(os.Args) < 2 || os.Args[1] != name {
			continue
		}
		arguments := os.Args[2:]
		if command.argumentCount >= 0 && len(arguments) != command.argumentCount || command.argumentCount < 0 && len(arguments) == 0 {
			break
		}
		if err := command.run(arguments); err != nil {
			os.Stderr.WriteString("vm-setup " + name + ": " + err.Error() + "\n")
			os.Exit(1)
		}
		return
	}
	os.Stderr.WriteString("usage: vm-setup " + strings.Join(usages, "|") + "\n")
	os.Exit(2)
}

// errorUnless returns an error for a failed function that has logged its own failure.
func errorUnless(passed bool) error {
	if !passed {
		return errors.New("the step failed")
	}
	return nil
}

// The IDs are caddy's and tailscaled's in /etc/confined.json.
const (
	caddyID     = 2001
	tailscaleID = 2005
)
