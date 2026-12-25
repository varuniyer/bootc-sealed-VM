package main

import (
	"encoding/pem"
	"errors"
	"os"
	"slices"
	"strings"
	"testing"
)

// releaseTestMachine answers the release test's commands for a published release 3 and the candidate 4, with
// instances as describe-instances' answer. The candidate's test VM is i-candidate and the published release's i-new.
func releaseTestMachine(t *testing.T, instances string) (*fakeMachine, *build) {
	t.Helper()
	m := installFakeMachine(t)
	// The candidate's registration reads the Secure Boot certificate, which makeRelease leaves in the release's directory.
	if err := errors.Join(os.Mkdir(releaseDirectory, 0o755), os.WriteFile(releaseDirectory+"/secureboot.crt",
		pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: []byte("certificate")}), 0o644)); err != nil {
		t.Fatal(err)
	}
	for part, answer := range map[string]string{
		"Values=bootc-vm --query": "ami-1\t3", "get-parameters": "tskey", "--filters Name=tag:Name,Values=bootc-release-test-vm": instances,
		"register-image":           "ami-candidate",
		"--image-id ami-candidate": "i-candidate", "--image-id ami-1": "i-new", "PrivateIpAddress": "10.0.0.5", "status --json": `{"MagicDNSSuffix":"t.ts.net"}`,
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

func TestReleaseTestBootsTheCandidateAndUpdatesTheTestVM(t *testing.T) {
	m, b := releaseTestMachine(t, "")
	if err := b.testRelease(b.settings["VM_AMI_NAME"], 4, "snap-4"); err != nil {
		t.Fatal(err)
	}
	order := []string{"--key latest", "register-image --name bootc-vm-candidate", "--image-id ami-candidate", "--upload-file release-test-token",
		"terminate-instances --instance-ids i-candidate", "wait instance-terminated --instance-ids i-candidate",
		"run-instances --launch-template LaunchTemplateName=bootc-release-test-vm --image-id ami-1",
		"--upload-file release-test-token", "--bucket test-bucket --key releases/4/image", "reboot-instances", "get-console-output",
		"create-tags --resources i-new --tags Key=release,Value=4", "stop-instances --instance-ids i-new", "deregister-image --image-id ami-candidate"}
	last := -1
	for _, part := range order {
		// The update test repeats some of the boot test's commands, so each step is sought after the one before it.
		at := slices.IndexFunc(m.lines[last+1:], func(line string) bool { return strings.Contains(line, part) }) + last + 1
		if at <= last {
			t.Fatalf("%q is missing after the step before it: %q", part, m.lines)
		}
		last = at
	}
	if ran(m, "releases-bucket") || ran(m, "tskey") || ran(m, "delete-snapshot") {
		t.Errorf("touched the release bucket or the snapshot, or named the key on a command line: %q", m.lines)
	}
}

func TestReleaseTestTrustsTheStagingRootsAlone(t *testing.T) {
	m, b := releaseTestMachine(t, "")
	if err := b.testRelease(b.settings["VM_AMI_NAME"], 4, "snap-4"); err != nil {
		t.Fatal(err)
	}
	checked := 0
	for _, line := range m.lines {
		if strings.Contains(line, "s_client") {
			checked++
			if !strings.Contains(line, "-verify_return_error -no-CApath -no-CAstore -CAfile letsencrypt/staging-roots.pem") {
				t.Errorf("openssl trusts other roots: %q", line)
			}
		} else if strings.Contains(line, "--proxytunnel") {
			checked++
			if !strings.Contains(line, "--cacert letsencrypt/staging-roots.pem") {
				t.Errorf("curl trusts other roots: %q", line)
			}
		}
	}
	if checked == 0 {
		t.Error("the test checked no certificate")
	}
}

func TestReleaseTestTerminatesAVMThatFails(t *testing.T) {
	m, b := releaseTestMachine(t, "")
	m.answers["get-console-output"] = "release 3 is the newest"
	if err := b.testRelease(b.settings["VM_AMI_NAME"], 4, "snap-4"); err == nil {
		t.Fatal("the test passed")
	}
	if !ran(m, "terminate-instances --instance-ids i-new") || ran(m, "create-tags") || !ran(m, "deregister-image --image-id ami-candidate") {
		t.Errorf("ran %q", m.lines)
	}
}

func TestReleaseTestWithoutAPublishedReleaseBootsTheCandidate(t *testing.T) {
	for name, published := range map[string]string{"no VM AMI": "", "a release that predates the test": "ami-1\tNone"} {
		t.Run(name, func(t *testing.T) {
			m, b := releaseTestMachine(t, "")
			m.answers["Values=bootc-vm --query"] = published
			if err := b.testRelease(b.settings["VM_AMI_NAME"], 4, "snap-4"); err != nil {
				t.Fatal(err)
			}
			m.index(t, "--upload-file release-test-token")
			m.index(t, "SEARCH SUBJECT")
			m.index(t, "gologdb.t.ts.net:7001")
			if ran(m, "--image-id ami-1") || ran(m, "reboot-instances") || ran(m, "test-bucket --key releases") {
				t.Errorf("ran the update test: %q", m.lines)
			}
		})
	}
}

func TestReleaseTestStopsAtACandidateThatFails(t *testing.T) {
	m, b := releaseTestMachine(t, "")
	m.answers["%{http_code}"] = "500"
	if err := b.testRelease(b.settings["VM_AMI_NAME"], 4, "snap-4"); err == nil {
		t.Fatal("the test passed")
	}
	if !ran(m, "terminate-instances --instance-ids i-candidate") || !ran(m, "deregister-image --image-id ami-candidate") || ran(m, "--image-id ami-1") {
		t.Errorf("ran %q", m.lines)
	}
}

func TestReleaseTestReusesOnlyAStoppedVMOfThePublishedRelease(t *testing.T) {
	m, b := releaseTestMachine(t, "i-old\tstopped\t2\ni-busy\trunning\t3\ni-kept\tstopped\t3")
	if err := b.testRelease(b.settings["VM_AMI_NAME"], 4, "snap-4"); err != nil {
		t.Fatal(err)
	}
	if !ran(m, "terminate-instances --instance-ids i-old i-busy") ||
		!ran(m, "start-instances --instance-ids i-kept") || ran(m, "--image-id ami-1") {
		t.Errorf("ran %q", m.lines)
	}
}

func TestReleaseTestWithoutWhatItNeeds(t *testing.T) {
	for name, missing := range map[string]func(*fakeMachine, *build){
		"domain": func(_ *fakeMachine, b *build) { b.settings["RELEASE_TEST_DOMAIN"] = "" },
		"key":    func(m *fakeMachine, _ *build) { m.answers["get-parameters"] = "" },
	} {
		t.Run(name, func(t *testing.T) {
			m, b := releaseTestMachine(t, "")
			missing(m, b)
			// The first release has no published release to update from, and fails all the same.
			m.answers["Values=bootc-vm --query"] = ""
			if err := b.testRelease(b.settings["VM_AMI_NAME"], 4, "snap-4"); err == nil || ran(m, "run-instances") {
				t.Errorf("returned %v after %q", err, m.lines)
			}
		})
	}
}
