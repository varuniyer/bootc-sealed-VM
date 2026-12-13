// Command setting-assignments prints a bash assignment of each setting in the settings.json on standard input.
package main

import (
	"commands"
	"commands/stdio"
)

func main() {
	stdio.Filter(0, "setting-assignments < settings.json", commands.SettingAssignments, "setting-assignments: standard input is no JSON object of uppercase names to strings, integers, and arrays of strings.")
}
