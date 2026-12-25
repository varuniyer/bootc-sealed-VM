package main

import (
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestFileContextsAgainstLibselinux compares lookup with libselinux's matchpathcon over this machine's files and
// policy, and over paths of the VM, in each of the file types.
func TestFileContextsAgainstLibselinux(t *testing.T) {
	// The selinux-policy stage sets REQUIRE_LIBSELINUX_TEST, under which the test fails where it would skip.
	skipUnlessRequired := t.Skip
	if os.Getenv("REQUIRE_LIBSELINUX_TEST") != "" {
		skipUnlessRequired = t.Fatal
	}
	if _, err := exec.LookPath("matchpathcon"); err != nil {
		skipUnlessRequired("matchpathcon is absent")
	}
	if _, err := os.Stat(fileContextsDirectory + "file_contexts"); err != nil {
		skipUnlessRequired(err)
	}
	contexts, err := loadedFileContexts()
	if err != nil {
		t.Fatal(err)
	}
	paths := []string{"/dev", "/dev/null", "/dev/console", "/dev/tpm0", "/dev/tpmrm0", "/dev/ptp0", "/dev/ptp_ena", "/dev/mapper/control",
		"/dev/mapper/var", "/dev/nvme0n1p1", "/dev/dm-0", "/dev/urandom", "/dev/pts/0", "/dev/shm", "/run", "/run/caddy", "/run/caddy/environment",
		"/run/tailscale/tailscaled.sock", "/run/boot-configuration", "/run/lock", "/run/gologdb/key.pem", "/run/erofs-verity-image/esp",
		"/run/tailnet-backends/imap", "/var", "/var/lib", "/var/lib/caddy/certificates/a.crt", "/var/lib/tailscale/tailscaled.state",
		"/var/lib/boot-configuration", "/var/lib/gologdb", "/var/lib/david", "/var/lib/solomail", "/var/tmp", "/var/run", "/var/lock",
		"/var/log", "/etc/resolv.conf", "/etc/passwd", "/etc/shadow", "/etc/hosts", "/etc/confined.json", "/usr/libexec/confined/init",
		"/usr/libexec/caddy", "/usr/bin/tailscaled", "/usr/lib/modules/7/modules.dep", "/home/user/.ssh/id_ed25519"}
	for _, root := range []string{"/dev", "/etc", "/run", "/var/lib", "/usr/bin", "/usr/libexec"} {
		filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
			if err == nil && len(paths) < 6000 && !strings.ContainsAny(path, " \n") {
				paths = append(paths, path)
			}
			return nil
		})
	}
	checked := 0
	for fileType, mode := range map[byte]string{'-': "file", 'd': "dir", 'c': "chr_file", 'b': "blk_file", 'l': "lnk_file", 's': "sock_file", 'p': "pipe"} {
		output, err := exec.Command("matchpathcon", append([]string{"-m", mode}, paths...)...).Output()
		if err != nil {
			t.Fatal(err)
		}
		lines := strings.Split(strings.TrimSpace(string(output)), "\n")
		if len(lines) != len(paths) {
			t.Fatalf("matchpathcon answered %d of %d paths", len(lines), len(paths))
		}
		for i, line := range lines {
			fields := strings.Fields(line)
			want := fields[len(fields)-1]
			got, ok := contexts.lookup(paths[i], fileType)
			if !ok {
				got = "<<none>>"
			}
			checked++
			if got != want {
				t.Errorf("%s of type %s: lookup gives %s, and libselinux %s", paths[i], mode, got, want)
				if checked > 20000 {
					t.FailNow()
				}
			}
		}
	}
	t.Logf("compared %d lookups", checked)
}
