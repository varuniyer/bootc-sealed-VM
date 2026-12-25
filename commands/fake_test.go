package commands

import (
	"math/rand"
	"sort"
	"strings"
	"testing"
)

func randomDigits(random *rand.Rand, n int) string {
	var digits strings.Builder
	for i := 0; i < n; i++ {
		digits.WriteByte(byte('0' + random.Intn(10)))
	}
	return digits.String()
}

// fakeMachine stands in for every function of io.go and records what the code under test does to it.
type fakeMachine struct {
	files       map[string]string
	unreadable  map[string]bool
	logs        []string
	stdout      string
	awsAnswers  map[string]string
	awsRequests []string
	writes      []string
}

// installFakeMachine replaces the functions of io.go for one test.
func installFakeMachine(t *testing.T) *fakeMachine {
	t.Helper()
	m := &fakeMachine{files: map[string]string{}, unreadable: map[string]bool{}, awsAnswers: map[string]string{}}
	savedReadFile, savedWriteFile, savedRename := readFile, writeFile, rename
	savedLogLine, savedAwsAPI, savedWriteStdout, savedListDirectory := logLine, awsAPI, writeStdout, listDirectory
	savedInstanceRole := fetchInstanceRole
	t.Cleanup(func() {
		readFile, writeFile, rename = savedReadFile, savedWriteFile, savedRename
		logLine, awsAPI, writeStdout, listDirectory = savedLogLine, savedAwsAPI, savedWriteStdout, savedListDirectory
		fetchInstanceRole = savedInstanceRole
	})
	readFile = func(path string) (string, bool) {
		content, ok := m.files[path]
		return content, ok && !m.unreadable[path]
	}
	writeFile = func(path string, text string) bool {
		m.files[path] = text
		m.writes = append(m.writes, path)
		return true
	}
	rename = func(from string, to string) bool {
		content, ok := m.files[from]
		if ok {
			m.files[to] = content
			delete(m.files, from)
		}
		return ok
	}
	fetchInstanceRole = func() (string, bool) { return "sealed-go-linux-vm", true }
	logLine = func(text string) { m.logs = append(m.logs, text) }
	awsAPI = func(service string, target string, request string) (string, bool) {
		m.awsRequests = append(m.awsRequests, service+" "+target+" "+request)
		answer, ok := m.awsAnswers[service+" "+target+" "+request]
		return answer, ok
	}
	writeStdout = func(text string) bool {
		m.stdout += text
		return true
	}
	listDirectory = func(path string) ([]string, bool) {
		var names []string
		for file := range m.files {
			if strings.HasPrefix(file, path+"/") && !strings.Contains(file[len(path)+1:], "/") {
				names = append(names, file[len(path)+1:])
			}
		}
		sort.Strings(names)
		return names, true
	}
	return m
}
