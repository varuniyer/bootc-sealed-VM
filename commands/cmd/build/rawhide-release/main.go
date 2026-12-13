// Command rawhide-release prints the release number of Fedora Rawhide from Bodhi's releases on standard
// input.
package main

import (
	"commands"
	"commands/stdio"
)

func main() {
	stdio.Filter(0, "rawhide-release < <Bodhi releases>", commands.RawhideRelease, "rawhide-release: standard input holds no FEDORA release of the rawhide branch whose version is an integer.")
}
