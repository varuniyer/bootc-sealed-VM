// Command vm-boot runs the step of the VM's boot that its first argument names.
package main

import (
	"os"

	"commands"
	"commands/stdio"
)

func main() {
	if len(os.Args) < 2 {
		stdio.ExitUsage("vm-boot <command>")
	}
	var run func() bool
	var usage string
	switch os.Args[1] {
	case "boot-configuration":
		usage = "vm-boot boot-configuration, with STATE_DIRECTORY and RUNTIME_DIRECTORY set"
		run = func() bool {
			stateDirectory, runtimeDirectory := os.Getenv("STATE_DIRECTORY"), os.Getenv("RUNTIME_DIRECTORY")
			if stateDirectory == "" || runtimeDirectory == "" {
				stdio.ExitUsage(usage)
			}
			return commands.BootConfiguration(stateDirectory, runtimeDirectory)
		}
	case "link-phc":
		usage, run = "vm-boot link-phc", commands.LinkPhc
	case "tailscale-up":
		usage, run = "vm-boot tailscale-up", commands.TailscaleUp
	case "wait-for-default-route":
		usage, run = "vm-boot wait-for-default-route", commands.WaitForDefaultRoute
	default:
		os.Stderr.WriteString("vm-boot has no command " + os.Args[1] + ".\n")
		os.Exit(2)
	}
	if len(os.Args) != 2 {
		stdio.ExitUsage(usage)
	}
	if !run() {
		os.Exit(1)
	}
}
