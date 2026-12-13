// Command planned-objects prints the object type of each operation of the plan on standard input
// that is no create.
package main

import (
	"commands"
	"commands/stdio"
)

func main() {
	stdio.Filter(0, "planned-objects < <plan>", commands.PlannedObjects, "planned-objects: standard input is no sequence of JSON objects with an @type and an object.")
}
