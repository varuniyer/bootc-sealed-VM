// Command device-preshared-keys prints a JSON object of each listed device's preshared key, which
// the secret store's directory, its argument, holds, and the wireguard-devices parameter on
// standard input lists. It removes the key of every device the parameter does not list.
package main

import (
	"io"
	"os"

	"commands"
)

func main() {
	devices, err := io.ReadAll(os.Stdin)
	if err != nil || len(os.Args) != 2 {
		os.Stderr.WriteString("usage: device-preshared-keys <directory> < <wireguard-devices>\n")
		os.Exit(2)
	}
	keys, ok := commands.DevicePresharedKeys(os.Args[1], string(devices))
	if !ok {
		os.Exit(1)
	}
	os.Stdout.WriteString(keys)
}
