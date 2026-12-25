package main

import (
	"errors"
	"os"
	"slices"
	"strings"
	"testing"
)

// releaseTestMachine answers the release test's commands for a published release 3 and the candidate 4, with
// instances as describe-instances' answer.
func releaseTestMachine(t *testing.T, instances string) (*fakeMachine, *build) {
	t.Helper()
	m := installFakeMachine(t)
	for part, answer := range map[string]string{
		"describe-images": "ami-1\t3", "get-parameters": "tskey", "--filters Name=tag:Name,Values=bootc-release-test-vm": instances,
		"run-instances": "i-new", "PrivateIpAddress": "10.0.0.5", "status --json": `{"MagicDNSSuffix":"t.ts.net"}`,
		"SEARCH SUBJECT": "* SEARCH 1", "%{http_code}": "308", "get-console-output": "erofs-verity-image release 4 is the newest",
	} {
		m.answers[part] = answer
	}
	answered := capture
	capture = func(commandLine ...string) (string, error) {
		output, err := answered(commandLine...)
		// DAVid returns the token that the test uploaded.
		if strings.Contains(commandLine[len(commandLine)-1], "/files/release-test-") {
			token, readError := os.ReadFile("release-test-token")
			return string(token), errors.Join(err, readError)
		}
		return output, err
	}
	b := testBuild()
	b.settings["RELEASE_TEST_DOMAIN"], b.settings["VM_INSTANCE_TYPE"] = "test.example", "m9g.medium"
	return m, b
}

func ran(m *fakeMachine, part string) bool {
	return slices.ContainsFunc(m.lines, func(line string) bool { return strings.Contains(line, part) })
}

func TestReleaseTestUpdatesTheTestVM(t *testing.T) {
	m, b := releaseTestMachine(t, "")
	if err := b.testRelease(b.settings["VM_AMI_NAME"], 4); err != nil {
		t.Fatal(err)
	}
	order := []string{"--key latest", "run-instances --launch-template LaunchTemplateName=bootc-release-test-vm --image-id ami-1",
		"--upload-file release-test-token", "--bucket test-bucket --key releases/4/image", "reboot-instances", "get-console-output",
		"create-tags --resources i-new --tags Key=release,Value=4", "stop-instances --instance-ids i-new"}
	last := -1
	for _, part := range order {
		at := m.index(t, part)
		if at < last {
			t.Errorf("%q runs before the step before it: %q", part, m.lines)
		}
		last = at
	}
	if ran(m, "releases-bucket") || ran(m, "tskey") {
		t.Errorf("touched the release bucket or named the key on a command line: %q", m.lines)
	}
}

func TestReleaseTestTerminatesAVMThatFails(t *testing.T) {
	m, b := releaseTestMachine(t, "")
	m.answers["get-console-output"] = "release 3 is the newest"
	if err := b.testRelease(b.settings["VM_AMI_NAME"], 4); err == nil {
		t.Fatal("the test passed")
	}
	if !ran(m, "terminate-instances --instance-ids i-new") || ran(m, "create-tags") {
		t.Errorf("ran %q", m.lines)
	}
}

func TestReleaseTestReusesOnlyAStoppedVMOfThePublishedRelease(t *testing.T) {
	m, b := releaseTestMachine(t, "i-old\tstopped\t2\ni-busy\trunning\t3\ni-kept\tstopped\t3")
	if err := b.testRelease(b.settings["VM_AMI_NAME"], 4); err != nil {
		t.Fatal(err)
	}
	if !ran(m, "terminate-instances --instance-ids i-old") || !ran(m, "terminate-instances --instance-ids i-busy") ||
		!ran(m, "start-instances --instance-ids i-kept") || ran(m, "run-instances") {
		t.Errorf("ran %q", m.lines)
	}
}

func TestReleaseTestWithoutWhatItNeeds(t *testing.T) {
	m, b := releaseTestMachine(t, "")
	b.settings["RELEASE_TEST_DOMAIN"] = ""
	if err := b.testRelease(b.settings["VM_AMI_NAME"], 4); err == nil || ran(m, "run-instances") {
		t.Errorf("an unset domain: %v, %q", err, m.lines)
	}
	m.answers["describe-images"] = "ami-1\tNone"
	if err := b.testRelease(b.settings["VM_AMI_NAME"], 4); err != nil || ran(m, "run-instances") {
		t.Errorf("a release that predates the test: %v, %q", err, m.lines)
	}
}
