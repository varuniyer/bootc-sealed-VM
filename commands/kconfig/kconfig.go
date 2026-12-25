// Package kconfig holds what the kernel builds share: the merging of configuration fragments and the make command.
package kconfig

import (
	"os"
	"strings"
)

// LLVMDirectory holds the kernel.org toolchain that fetch-llvm unpacks, and MakeLLVM is the make command that
// builds with it.
const LLVMDirectory = "/llvm"

var MakeLLVM = []string{"make", "LLVM=" + LLVMDirectory + "/bin/"}

// Option returns the option that a line sets or leaves off, as in CONFIG_X=y or # CONFIG_X is not set.
func Option(line string) (string, bool) {
	if name, _, set := strings.Cut(line, "="); set && strings.HasPrefix(name, "CONFIG_") {
		return name, true
	}
	if rest, found := strings.CutPrefix(line, "# CONFIG_"); found {
		if name, off := strings.CutSuffix(rest, " is not set"); off {
			return "CONFIG_" + name, true
		}
	}
	return "", false
}

// merge returns the configuration without its lines for the fragment's options, with the fragment appended.
func merge(configuration, fragment string) string {
	inFragment := map[string]bool{}
	for _, line := range strings.Split(fragment, "\n") {
		if name, ok := Option(line); ok {
			inFragment[name] = true
		}
	}
	var merged strings.Builder
	for _, line := range strings.Split(strings.TrimSuffix(configuration, "\n"), "\n") {
		if name, ok := Option(line); !ok || !inFragment[name] {
			merged.WriteString(line + "\n")
		}
	}
	merged.WriteString(fragment)
	return merged.String()
}

func MergeFiles(configurationFile, fragmentFile, outputFile string) error {
	configuration, err := os.ReadFile(configurationFile)
	if err != nil {
		return err
	}
	fragment, err := os.ReadFile(fragmentFile)
	if err != nil {
		return err
	}
	return os.WriteFile(outputFile, []byte(merge(string(configuration), string(fragment))), 0o644)
}
