package commands

import (
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"os/signal"
	"strings"
	"syscall"
	"time"
)

// The functions of this file are the package's whole contact with the machine. Each child shares
// its program's standard error, which reaches the journal.

// fetchParameter returns the VM parameter key, as the fetch-parameter command prints it.
var fetchParameter = func(key string) (string, bool) {
	command := exec.Command("/opt/scripts/script-utils", "fetch-parameter", key)
	command.Stderr = os.Stderr
	answer, err := command.Output()
	return string(answer), err == nil
}

var readFile = func(path string) (string, bool) {
	data, err := os.ReadFile(path)
	return string(data), err == nil
}

var fileExists = func(path string) bool {
	_, err := os.Stat(path)
	return !errors.Is(err, fs.ErrNotExist)
}

var writeFile = func(path string, text string) bool {
	return os.WriteFile(path, []byte(text), 0o666) == nil
}

var rename = func(from string, to string) bool {
	return os.Rename(from, to) == nil
}

var lookupEnv = os.LookupEnv

var logLine = func(text string) {
	os.Stderr.WriteString(text + "\n")
}

// wg runs wg's subcommand on wg0 with configuration on its standard input, so each key reaches wg
// through a pipe.
var wg = func(subcommand string, configuration string) bool {
	command := exec.Command("wg", subcommand, "wg0", "/dev/stdin")
	command.Stdin = strings.NewReader(configuration)
	command.Stdout, command.Stderr = os.Stdout, os.Stderr
	return command.Run() == nil
}

// psql returns what query prints, unaligned and without headers, in a session of database as
// user with PGOPTIONS set to options.
var psql = func(options string, database string, user string, query string) (string, bool) {
	command := exec.Command("psql", "-d", database, "-U", user, "-XAtq", "-v", "ON_ERROR_STOP=1", "-c", query)
	command.Env = append(os.Environ(), "PGOPTIONS="+options)
	command.Stderr = os.Stderr
	answer, err := command.Output()
	return string(answer), err == nil
}

// wgTransfer returns what wg show prints of wg0's transfer counters, a line for each peer.
var wgTransfer = func() (string, bool) {
	command := exec.Command("wg", "show", "wg0", "transfer")
	command.Stderr = os.Stderr
	answer, err := command.Output()
	return string(answer), err == nil
}

// currentHour returns the clock's hour in UTC, like 2026-12-04T13:00Z.
var currentHour = func() string {
	return time.Now().UTC().Format("2006-01-02T15:00Z")
}

var terminations = make(chan os.Signal, 1)

// waitMinute returns true after one minute, and false as soon as the process has received SIGTERM
// since the first call.
var waitMinute = func() bool {
	signal.Notify(terminations, syscall.SIGTERM)
	select {
	case <-terminations:
		return false
	case <-time.After(time.Minute):
		return true
	}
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

var removeFile = func(path string) bool {
	return os.Remove(path) == nil
}
