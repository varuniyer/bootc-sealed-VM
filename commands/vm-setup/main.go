// Command vm-setup sets up the part of the VM that the command in its first argument names: the
// image at its build, and /var, its directories, and the clock at each boot.
package main

import "os"

func main() {
	run := map[string]func() error{
		"enable-phc":      enablePHC,
		"find-var":        printFoundVar,
		"image":           setUpImage,
		"unlock-var":      unlockVar,
		"var-directories": makeVarDirectories,
	}
	if len(os.Args) != 2 || run[os.Args[1]] == nil {
		os.Stderr.WriteString("usage: vm-setup enable-phc|find-var|image|unlock-var|var-directories\n")
		os.Exit(2)
	}
	if err := run[os.Args[1]](); err != nil {
		os.Stderr.WriteString("vm-setup " + os.Args[1] + ": " + err.Error() + "\n")
		os.Exit(1)
	}
}

// The IDs are caddy's and tailscaled's in /etc/confined.json and nftables.conf.
const (
	caddyID     = 2001
	tailscaleID = 2005
)
