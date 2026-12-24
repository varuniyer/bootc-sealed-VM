package main

import (
	"errors"
	"os"
	"strings"
	"testing"
	"time"
)

// fakeMachine records each command line and answers it from a key of answers that the line contains.
type fakeMachine struct {
	lines   []string
	answers map[string]string
	fails   string
	pauses  int
}

func installFakeMachine(t *testing.T) *fakeMachine {
	t.Helper()
	t.Chdir(t.TempDir())
	m := &fakeMachine{answers: map[string]string{}}
	savedRun, savedCapture, savedPause := run, capture, pause
	t.Cleanup(func() { run, capture, pause = savedRun, savedCapture, savedPause })
	record := func(commandLine []string) (string, error) {
		line := strings.Join(commandLine, " ")
		m.lines = append(m.lines, line)
		if m.fails != "" && strings.Contains(line, m.fails) {
			return "", errors.New(line + ": exit status 1")
		}
		for part, answer := range m.answers {
			if strings.Contains(line, part) {
				return answer, nil
			}
		}
		return "", nil
	}
	run = func(commandLine ...string) error { _, err := record(commandLine); return err }
	capture = func(commandLine ...string) (string, error) { return record(commandLine) }
	pause = func(time.Duration) { m.pauses++ }
	return m
}

func testBuild() *build {
	return &build{logBucket: "logs", buildRun: "r1", instanceID: "i-2", goVersion: "go1.27.5",
		settings: map[string]string{"BUILD_INSTANCE_NAME": "bootc-build"}}
}

// verdictHash is the SHA-256 of "go1.27.5\nc0ffee\n", the Go release and the commit of the build's clone.
const verdictHash = "696b93642a6791f64345aebae34ef5d695c21dc549404dba7feae5c266a60e5e"

func TestWaitForVerdict(t *testing.T) {
	for name, test := range map[string]struct {
		keys   string
		fails  bool
		pauses int
	}{
		"passed":             {keys: "test-verdicts/r1/" + verdictHash + "-passed"},
		"failed":             {keys: "test-verdicts/r1/" + verdictHash + "-failed", fails: true},
		"other sources":      {keys: "test-verdicts/r1/def-passed", fails: true},
		"no verdict in time": {keys: "None", fails: true, pauses: 149},
	} {
		t.Run(name, func(t *testing.T) {
			m := installFakeMachine(t)
			m.answers["rev-parse"], m.answers["list-objects-v2"] = "c0ffee", test.keys
			err := testBuild().waitForVerdict()
			if (err != nil) != test.fails || m.pauses != test.pauses {
				t.Errorf("returned %v after %d pauses", err, m.pauses)
			}
		})
	}
}

func TestNewBuild(t *testing.T) {
	installFakeMachine(t)
	saved := instanceMetadata
	t.Cleanup(func() { instanceMetadata = saved })
	instanceMetadata = func() (func(string) (string, bool), bool) {
		return func(path string) (string, bool) { return "of " + path, true }, true
	}
	for _, name := range []string{"BUILD_LOG_BUCKET", "BUILDER_BUCKET", "AWS_DEFAULT_REGION"} {
		t.Setenv(name, name)
	}
	if err := errors.Join(os.WriteFile("settings.json", []byte(`{"VM_AMI_NAME":"vm"}`), 0o644), os.WriteFile("go-version", []byte("go1.27.5\n"), 0o644)); err != nil {
		t.Fatal(err)
	}
	b, err := newBuild()
	if err != nil {
		t.Fatal(err)
	}
	if b.goVersion != "go1.27.5" || b.logBucket != "BUILD_LOG_BUCKET" || b.buildRun != "of tags/instance/BuildRun" || os.Getenv("AWS_DEFAULT_REGION") != "of placement/region" {
		t.Errorf("newBuild() = %+v", b)
	}
	t.Setenv("BUILD_LOG_BUCKET", "")
	if _, err := newBuild(); err == nil {
		t.Error("newBuild accepted an unset bucket")
	}
}

func TestTerminateOlderBuilds(t *testing.T) {
	m := installFakeMachine(t)
	m.answers["--instance-ids i-2 --query"] = "2026-01-01T00:00:00+00:00"
	m.answers["--filters Name=tag:Name,Values=bootc-build"] = "i-0\ti-1"
	if err := testBuild().terminateOlderBuilds(); err != nil {
		t.Fatal(err)
	}
	if last := m.lines[len(m.lines)-1]; last != "aws ec2 terminate-instances --instance-ids i-0 i-1" {
		t.Errorf("ran %q", last)
	}
}
