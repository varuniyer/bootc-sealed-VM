package commands

import "os"

// The functions of this file and of vm_boot_io.go are the package's whole contact with the machine.

var readFile = func(path string) (string, bool) {
	data, err := os.ReadFile(path)
	return string(data), err == nil
}

var writeFile = func(path string, text string) bool {
	return os.WriteFile(path, []byte(text), 0o666) == nil
}

var rename = func(from string, to string) bool {
	return os.Rename(from, to) == nil
}

var logLine = func(text string) {
	os.Stderr.WriteString(text + "\n")
}

var writeStdout = func(text string) bool {
	_, err := os.Stdout.WriteString(text)
	return err == nil
}

// listDirectory returns the names of the directory's entries in sorted order.
var listDirectory = func(path string) ([]string, bool) {
	entries, err := os.ReadDir(path)
	names := make([]string, len(entries))
	for i, entry := range entries {
		names[i] = entry.Name()
	}
	return names, err == nil
}
