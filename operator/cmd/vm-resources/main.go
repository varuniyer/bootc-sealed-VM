// vm-resources runs the command of package resources that its arguments name.
package main

import (
	"os"

	resources "vm-resources"
	"vm-resources/machine"
)

func main() {
	machine.Start()
	status := resources.Run(os.Args[1:])
	machine.Stop()
	os.Exit(status)
}
