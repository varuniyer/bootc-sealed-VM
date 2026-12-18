package commands

import (
	"bytes"
	"encoding/base64"
	"math/rand"
	"sort"
	"strings"
	"testing"
)

// testKey returns a WireGuard key of 32 bytes that all hold b, in base64.
func testKey(b byte) string {
	return base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{b}, 32))
}

func randomDigits(random *rand.Rand, n int) string {
	var digits strings.Builder
	for i := 0; i < n; i++ {
		digits.WriteByte(byte('0' + random.Intn(10)))
	}
	return digits.String()
}

type wgCall struct {
	subcommand    string
	configuration string
}

// fakeMachine stands in for every function of io.go and records what the code under test does to it.
type fakeMachine struct {
	files        map[string]string
	unreadable   map[string]bool
	parameters   map[string]string
	environment  map[string]string
	wgFails      map[string]bool
	wgCalls      []wgCall
	psqlAnswer   string
	psqlOK       bool
	psqlCalls    int
	logs         []string
	stdout       string
	awsAnswers   map[string]string
	awsRequests  []string
	transfers    []string
	transferNext int
	hours        []string
	hourNext     int
	minutes      int
	writes       []string
}

// installFakeMachine replaces the functions of io.go for one test.
func installFakeMachine(t *testing.T) *fakeMachine {
	t.Helper()
	m := &fakeMachine{files: map[string]string{}, unreadable: map[string]bool{}, parameters: map[string]string{}, environment: map[string]string{},
		wgFails: map[string]bool{}, awsAnswers: map[string]string{}, psqlOK: true}
	savedFetchParameter, savedReadFile, savedFileExists, savedWriteFile, savedRename := fetchParameter, readFile, fileExists, writeFile, rename
	savedLookupEnv, savedLogLine, savedWg, savedPsql, savedWgTransfer := lookupEnv, logLine, wg, psql, wgTransfer
	savedCurrentHour, savedWaitMinute, savedAwsAPI, savedWriteStdout := currentHour, waitMinute, awsAPI, writeStdout
	savedListDirectory, savedRemoveFile := listDirectory, removeFile
	t.Cleanup(func() {
		fetchParameter, readFile, fileExists, writeFile, rename = savedFetchParameter, savedReadFile, savedFileExists, savedWriteFile, savedRename
		lookupEnv, logLine, wg, psql, wgTransfer = savedLookupEnv, savedLogLine, savedWg, savedPsql, savedWgTransfer
		currentHour, waitMinute, awsAPI, writeStdout = savedCurrentHour, savedWaitMinute, savedAwsAPI, savedWriteStdout
		listDirectory, removeFile = savedListDirectory, savedRemoveFile
	})
	fetchParameter = func(key string) (string, bool) {
		value, ok := m.parameters[key]
		return value, ok
	}
	readFile = func(path string) (string, bool) {
		content, ok := m.files[path]
		return content, ok && !m.unreadable[path]
	}
	fileExists = func(path string) bool {
		_, ok := m.files[path]
		return ok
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
	lookupEnv = func(name string) (string, bool) {
		value, ok := m.environment[name]
		return value, ok
	}
	logLine = func(text string) { m.logs = append(m.logs, text) }
	wg = func(subcommand string, configuration string) bool {
		m.wgCalls = append(m.wgCalls, wgCall{subcommand, configuration})
		return !m.wgFails[subcommand]
	}
	psql = func(options string, database string, user string, query string) (string, bool) {
		m.psqlCalls++
		if options != jobPeersOptions || database != "experiments" || user != "wireguard_sync" || query != jobPeersQuery {
			t.Errorf("psql got options %q, database %q, user %q, and query %q", options, database, user, query)
		}
		return m.psqlAnswer, m.psqlOK
	}
	wgTransfer = func() (string, bool) {
		if m.transferNext >= len(m.transfers) {
			return "", false
		}
		m.transferNext++
		return m.transfers[m.transferNext-1], true
	}
	currentHour = func() string {
		if m.hourNext >= len(m.hours) {
			return m.hours[len(m.hours)-1]
		}
		m.hourNext++
		return m.hours[m.hourNext-1]
	}
	waitMinute = func() bool {
		if m.minutes == 0 {
			return false
		}
		m.minutes--
		return true
	}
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
	removeFile = func(path string) bool {
		_, ok := m.files[path]
		delete(m.files, path)
		return ok
	}
	return m
}
