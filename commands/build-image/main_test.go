package main

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"math/big"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"commands/versionlist"
)

// fakeMachine records each command line and answers it from a key of answers that the line contains. key answers
// kms sign with its signature over the message file, unless answers names kms sign.
type fakeMachine struct {
	lines   []string
	answers map[string]string
	fails   string
	pauses  int
	key     *rsa.PrivateKey
}

// testdata is the authenticode package's, resolved before a test changes the working directory.
var testdata, _ = filepath.Abs("../authenticode/testdata")

func installFakeMachine(t *testing.T) *fakeMachine {
	t.Helper()
	t.Chdir(t.TempDir())
	m := &fakeMachine{answers: map[string]string{}}
	savedRun, savedCapture, savedPause, savedStart := run, capture, pause, start
	t.Cleanup(func() { run, capture, pause, start = savedRun, savedCapture, savedPause, savedStart })
	record := func(commandLine []string) (string, error) {
		line := strings.Join(commandLine, " ")
		m.lines = append(m.lines, line)
		if m.fails != "" && strings.Contains(line, m.fails) {
			return "", errors.New(line + ": exit status 1")
		}
		if m.key != nil && strings.Contains(line, "kms sign") {
			return m.sign(t, commandLine), nil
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
	start = func(commandLine ...string) (func() error, error) {
		_, err := record(commandLine)
		return func() error { return run("stop", commandLine[0]) }, err
	}
	return m
}

// sign returns the base64 signature of the fake KMS over the file of the kms sign command line.
func (m *fakeMachine) sign(t *testing.T, commandLine []string) string {
	t.Helper()
	file, _ := strings.CutPrefix(commandLine[slices.Index(commandLine, "--message")+1], "fileb://")
	message, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256(message)
	signed := digest[:]
	if commandLine[slices.Index(commandLine, "--message-type")+1] == "DIGEST" {
		signed = message
	}
	signature, err := rsa.SignPKCS1v15(rand.Reader, m.key, crypto.SHA256, signed)
	if err != nil {
		t.Fatal(err)
	}
	return base64.StdEncoding.EncodeToString(signature)
}

func testKey(t *testing.T) (*rsa.PrivateKey, []byte) {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKIXPublicKey(&key.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	return key, pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der})
}

func (m *fakeMachine) index(t *testing.T, part string) int {
	t.Helper()
	i := slices.IndexFunc(m.lines, func(line string) bool { return strings.Contains(line, part) })
	if i < 0 {
		t.Fatalf("no command holds %q in %q", part, m.lines)
	}
	return i
}

func testBuild() *build {
	return &build{releaseBucket: "releases-bucket", releaseTestBucket: "test-bucket", rpmBucket: "rpms", logBucket: "logs", buildRun: "r1", instanceID: "i-2", goVersion: "go1.27.5",
		settings: map[string]string{"BUILD_INSTANCE_NAME": "sealed-go-linux-build", "IMAGE_KEY": "alias/image", "PCR_KEY": "alias/pcr", "SECUREBOOT_KEY": "alias/sb",
			"BUILD_PARAMETER_PATH": "/sealed-go-linux-build/", "BUILDER_DIGEST_PARAMETER": "builder-digest", "VM_AMI_NAME": "sealed-go-linux-vm"}}
}

func TestNextRelease(t *testing.T) {
	manifest := `{"release":7,"image":{"size":1,"chunk_sha256":["x"]}}`
	key, public := testKey(t)
	digest := sha256.Sum256([]byte(manifest))
	signature, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, digest[:])
	if err != nil {
		t.Fatal(err)
	}
	for name, test := range map[string]struct {
		keys     string
		tampered bool
		want     int
		err      bool
	}{
		"an empty bucket":                {keys: "None", want: 1},
		"a directory past latest":        {keys: "latest\treleases/7/image\treleases/9/kernel", want: 10},
		"latest past the directories":    {keys: "latest\treleases/3/image", want: 8},
		"latest without directories":     {keys: "latest", want: 8},
		"latest under another signature": {keys: "latest", tampered: true, err: true},
	} {
		t.Run(name, func(t *testing.T) {
			m := installFakeMachine(t)
			m.answers["list-objects-v2"] = test.keys
			published := base64.StdEncoding.EncodeToString(signature) + "\n" + manifest
			if test.tampered {
				published += " "
			}
			if err := errors.Join(os.Mkdir("erofs-verity-image", 0o755), os.WriteFile("erofs-verity-image/image.pub", public, 0o644),
				os.WriteFile("published-latest", []byte(published), 0o644)); err != nil {
				t.Fatal(err)
			}
			got, err := testBuild().nextRelease()
			if got != test.want || (err != nil) != test.err {
				t.Errorf("nextRelease() = %d, %v, want %d and error %v", got, err, test.want, test.err)
			}
		})
	}
}

func TestRestoreStopsOnASignatureThatFails(t *testing.T) {
	m := installFakeMachine(t)
	m.answers["get-object"] = "c2ln"
	_, public := testKey(t)
	if err := errors.Join(os.WriteFile(cachePublicKey, public, 0o644), os.WriteFile(entryArchive, []byte("archive"), 0o644)); err != nil {
		t.Fatal(err)
	}
	if err := (&cache{bucket: "rpms"}).restore("entry", "out"); err == nil {
		t.Fatal("restore accepted an entry whose signature fails")
	}
	if slices.ContainsFunc(m.lines, func(line string) bool { return strings.HasPrefix(line, "tar ") }) {
		t.Errorf("ran %q", m.lines)
	}
	statement, err := os.ReadFile(entryStatement)
	// The statement names the entry and the SHA-256 of "archive".
	if want := "entry 0eb3e36bfb24dcd9bb1d1bece1531216b59539a8fde17ee80224af0653c92aa3\n"; err != nil || string(statement) != want {
		t.Errorf("the statement is %q (%v)", statement, err)
	}
}

func TestStoreNeverReplacesAnEntry(t *testing.T) {
	m := installFakeMachine(t)
	m.answers["kms sign"] = "c2ln"
	if err := os.WriteFile(entryArchive, []byte("archive"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := (&cache{bucket: "rpms", signingKey: "alias/rpm-cache"}).store("entry", "out"); err != nil {
		t.Fatal(err)
	}
	line := m.lines[m.index(t, "put-object")]
	if !strings.Contains(line, "--if-none-match *") || !strings.Contains(line, "signature=c2ln") {
		t.Errorf("ran %q", line)
	}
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

func TestPublishMovesLatestLast(t *testing.T) {
	m := installFakeMachine(t)
	if err := testBuild().publish("releases-bucket", 4); err != nil {
		t.Fatal(err)
	}
	for _, file := range []string{"image", "kernel", "signed-pcr-policy"} {
		line := m.lines[m.index(t, "--key releases/4/"+file)]
		if !strings.HasSuffix(line, "--if-none-match *") {
			t.Errorf("replaces objects: %q", line)
		}
	}
	if last := m.lines[len(m.lines)-1]; !strings.Contains(last, "--key latest ") {
		t.Errorf("the last command is %q", last)
	}
}

func TestPublishStopsBeforeLatest(t *testing.T) {
	m := installFakeMachine(t)
	m.fails = "releases/4/kernel"
	if err := testBuild().publish("releases-bucket", 4); err == nil {
		t.Fatal("publish passed")
	}
	if slices.ContainsFunc(m.lines, func(line string) bool { return strings.Contains(line, "--key latest") }) {
		t.Errorf("moved latest: %q", m.lines)
	}
}

// prepareRelease makes what makeRelease reads under the working directory, with one test key as the KMS keys.
func prepareRelease(t *testing.T, m *fakeMachine) {
	t.Helper()
	image, err := os.ReadFile(filepath.Join(testdata, "tiny.efi"))
	if err != nil {
		t.Fatal(err)
	}
	var public []byte
	m.key, public = testKey(t)
	template := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "test"}}
	certificate, err := x509.CreateCertificate(rand.Reader, template, template, &m.key.PublicKey, m.key)
	if err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(os.MkdirAll("kernel-modules/7.0", 0o755), os.WriteFile("kernel-command-line", []byte("panic=10\n"), 0o644),
		os.Mkdir("erofs-verity-image", 0o755), os.WriteFile("erofs-verity-image/pcr.pub", public, 0o644),
		os.Mkdir("kernel-tree", 0o755), os.WriteFile("kernel-tree/base.config", nil, 0o644)); err != nil {
		t.Fatal(err)
	}
	// The containers, which the fake leaves out, write these files.
	written := map[string]struct {
		file    string
		content []byte
	}{"kernel-config": {"release/kernel.config", nil}, "cp arch/arm64/boot/Image": {"release/Image", image},
		"pcr-policy -kernel": {"release/approved", []byte("policy")}, "manifest -release": {"release/manifest", []byte("{}")}}
	fake := run
	run = func(commandLine ...string) error {
		for part, output := range written {
			if strings.Contains(strings.Join(commandLine, " "), part) {
				if err := os.WriteFile(output.file, output.content, 0o644); err != nil {
					return err
				}
			}
		}
		return fake(commandLine...)
	}
	m.answers["ssm get-parameter"] = string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: certificate}))
}

func TestMakeReleaseSignsInOrder(t *testing.T) {
	m := installFakeMachine(t)
	prepareRelease(t, m)
	if err := testBuild().makeRelease(5); err != nil {
		t.Fatal(err)
	}
	order := []string{"make-image", "kernel-config", "olddefconfig", "--message-type RAW --message fileb://release/Image.sattrs",
		"pcr-policy -kernel", "fileb://release/approved", "signed-pcr-policy -pcr-policy",
		"-release 5 -image", "--message-type DIGEST --message fileb://release/manifest.digest", "erofs-verity-image latest"}
	last := -1
	for _, part := range order {
		at := m.index(t, part)
		if at < last {
			t.Errorf("%q runs before the step before it: %q", part, m.lines)
		}
		last = at
	}
	kernel, err := os.ReadFile("release/kernel")
	if err != nil || len(kernel) <= 1032 {
		t.Errorf("release/kernel holds %d bytes (%v)", len(kernel), err)
	}
}

func TestMakeReleaseStopsAtASignatureOfAnotherKey(t *testing.T) {
	for name, test := range map[string]struct{ replaced, next string }{
		"Secure Boot": {"", "pcr-policy"},
		"PCR policy":  {"erofs-verity-image/pcr.pub", "signed-pcr-policy -pcr-policy"},
	} {
		t.Run(name, func(t *testing.T) {
			m := installFakeMachine(t)
			prepareRelease(t, m)
			key, public := testKey(t)
			if test.replaced == "" {
				m.key = key
			} else if err := os.WriteFile(test.replaced, public, 0o644); err != nil {
				t.Fatal(err)
			}
			if err := testBuild().makeRelease(5); err == nil {
				t.Fatal("makeRelease passed")
			}
			if slices.ContainsFunc(m.lines, func(line string) bool { return strings.Contains(line, test.next) }) {
				t.Errorf("continued: %q", m.lines)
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
	for _, name := range []string{"RELEASE_BUCKET", "RPM_BUCKET", "BUILD_LOG_BUCKET", "RELEASE_TEST_BUCKET", "BUILDER_BUCKET", "AWS_DEFAULT_REGION"} {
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
	m.answers["--filters Name=tag:Name,Values=sealed-go-linux-build"] = "i-0\ti-1"
	if err := testBuild().terminateOlderBuilds(); err != nil {
		t.Fatal(err)
	}
	if last := m.lines[len(m.lines)-1]; last != "aws ec2 terminate-instances --instance-ids i-0 i-1" {
		t.Errorf("ran %q", last)
	}
}

// writeVersionFiles writes the files of the rootfs and builder trees that a release's dependencies come from.
func writeVersionFiles(t *testing.T, builderVersions string) {
	t.Helper()
	for file, content := range map[string]string{rootfsTree + "/etc/ssl/certs/ca-certificates.crt": "x509roots/fallback v0.1\n",
		builderTree + versionlist.BuilderFile: builderVersions} {
		if err := errors.Join(os.MkdirAll(filepath.Dir(file), 0o755), os.WriteFile(file, []byte(content), 0o644)); err != nil {
			t.Fatal(err)
		}
	}
}

func TestGitHubReleaseDependencies(t *testing.T) {
	m := installFakeMachine(t)
	m.answers["tailscale version"] = "1.106.7\n  commit: x"
	writeVersionFiles(t, "builder gcc 16.1.0\n")
	b := testBuild()
	b.websiteVersions = "website Hugo v0.1.0\n"
	b.caddyTag, b.newest = "v2.11.9", versions{kernel: "7.3.11", llvm: "23.1.8", refpolicy: "2.20260922", selinux: "3.12.1"}
	if err := b.publishReleaseOfBuild(); err != nil {
		t.Fatal(err)
	}
	dependencies, err := os.ReadFile(dependenciesFile)
	want := "dependency Go go1.27.5\ndependency Caddy v2.11.9\ndependency Tailscale 1.106.7\ndependency Linux 7.3.11\n" +
		"dependency refpolicy 2.20260922\ndependency SELinux 3.12.1\ndependency CA-certificates v0.1\n" +
		"builder LLVM 23.1.8\nbuilder gcc 16.1.0\nwebsite Hugo v0.1.0\n"
	if err != nil || string(dependencies) != want {
		t.Errorf("dependencies.txt holds %q (%v)", dependencies, err)
	}
}

func TestPublishReleaseRunsSignedGoBuildWithTheTokenInItsEnvironment(t *testing.T) {
	m := installFakeMachine(t)
	m.answers["ssm get-parameters"] = "secret"
	writeVersionFiles(t, "")
	b := testBuild()
	b.settings["GITHUB_REPOSITORY"] = "o/r"
	recorded := run
	var token string
	run = func(commandLine ...string) error {
		token = os.Getenv("GITHUB_TOKEN")
		return recorded(commandLine...)
	}
	if err := b.publishReleaseOfBuild(); err != nil {
		t.Fatal(err)
	}
	if last := m.lines[len(m.lines)-1]; token != "secret" || last != "signed-go-build release -github o/r -dependencies dependencies.txt . /root/website" {
		t.Errorf("ran %q with the token %q", last, token)
	}
	if slices.ContainsFunc(m.lines, func(line string) bool { return strings.Contains(line, "secret") }) || os.Getenv("GITHUB_TOKEN") != "" {
		t.Error("the token outlived the command or reached a command line")
	}
}

func TestPublishReleaseWithoutAToken(t *testing.T) {
	m := installFakeMachine(t)
	writeVersionFiles(t, "")
	if err := testBuild().publishReleaseOfBuild(); err != nil || slices.ContainsFunc(m.lines, func(line string) bool { return strings.HasPrefix(line, "git ") }) {
		t.Errorf("returned %v after %q", err, m.lines)
	}
}
