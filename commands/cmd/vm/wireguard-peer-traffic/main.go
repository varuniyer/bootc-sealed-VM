// Command wireguard-peer-traffic logs each hour's traffic with wg0's peers until it is stopped.
package main

import (
	"os"

	"commands"
)

func main() {
	if !commands.LogTraffic() {
		os.Exit(1)
	}
}
