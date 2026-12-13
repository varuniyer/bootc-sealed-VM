// Command wireguard-peers runs one sync of wg0's peers.
package main

import (
	"os"

	"commands"
)

func main() {
	if !commands.Sync() {
		os.Exit(1)
	}
}
