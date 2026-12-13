// Command plan-differences prints a line for each value that the plan, its first argument, sets and
// Stalwart's snapshot, its second, lacks or holds with another value.
package main

import (
	"os"

	"commands"
)

func main() {
	if len(os.Args) != 3 {
		os.Stderr.WriteString("usage: plan-differences <plan> <snapshot>\n")
		os.Exit(2)
	}
	plan, err1 := os.ReadFile(os.Args[1])
	snapshot, err2 := os.ReadFile(os.Args[2])
	if err1 != nil || err2 != nil {
		os.Stderr.WriteString("plan-differences: the plan or the snapshot cannot be read.\n")
		os.Exit(1)
	}
	differences, ok := commands.PlanDifferences(string(plan), string(snapshot))
	if !ok {
		os.Stderr.WriteString("plan-differences: the plan or the snapshot is no sequence of Stalwart operations.\n")
		os.Exit(1)
	}
	os.Stdout.WriteString(differences)
}
