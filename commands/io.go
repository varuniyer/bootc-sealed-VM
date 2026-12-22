package commands

import (
	"os"
	"os/exec"
)

// The functions of this file are the package's whole contact with the machine. Each child shares
// its program's standard error, which reaches the console.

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

// awsAPI returns what aws-api.sh prints for the action target of the AWS service whose endpoint
// prefix is service, called with the JSON request.
var awsAPI = func(service string, target string, request string) (string, bool) {
	command := exec.Command("/opt/scripts/aws-api.sh", service, target, request)
	command.Stderr = os.Stderr
	answer, err := command.Output()
	return string(answer), err == nil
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
