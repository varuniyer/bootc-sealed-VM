// Command compile-selinux-policy compiles the SELinux reference policy of the version that refpolicy_version names,
// with checkpolicy and libsepol of the release that selinux_version names, and installs it under /selinux-policy.
package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"

	"commands/execute"
	"commands/fetch"
	"commands/signed"
)

const (
	signingKeys     = "/signing-keys/"
	policyDirectory = "/selinux-policy"
)

// checkListed fails unless the signed list states the file's SHA-256 under its name, which binds the version.
func checkListed(list, file string) error {
	want, err := signed.SHA256(file)
	if err != nil {
		return err
	}
	for _, line := range strings.Split(list, "\n") {
		if fields := strings.Fields(line); len(fields) == 2 && fields[0] == want && strings.TrimPrefix(fields[1], "*") == filepath.Base(file) {
			return nil
		}
	}
	return fmt.Errorf("the signed checksums lack %s with the hash %s", filepath.Base(file), want)
}

// unpack extracts the archive in directory and returns the directory <name> that it must hold, so a signed archive
// of another release fails.
func unpack(directory, archive, name string) (string, error) {
	if err := execute.Run(exec.Command("tar", "-C", directory, "-xf", filepath.Join(directory, archive), "--no-same-owner")); err != nil {
		return "", err
	}
	path := filepath.Join(directory, name)
	_, err := os.Stat(path)
	return path, err
}

// checkInitLabel fails unless the policy labels the init init_exec_t. vm-setup image states why the init needs it.
func checkInitLabel(fileContexts string) error {
	for _, line := range strings.Split(fileContexts, "\n") {
		if fields := strings.Fields(line); len(fields) > 1 && fields[0] == "/usr/libexec/confined/init" && strings.Contains(fields[len(fields)-1], ":init_exec_t:") {
			return nil
		}
	}
	return errors.New("the policy must label /usr/libexec/confined/init init_exec_t")
}

func compile(policyRelease, selinuxRelease string) error {
	if !regexp.MustCompile(`\A2\.[0-9]{8}\z`).MatchString(policyRelease) || !regexp.MustCompile(`\A[0-9]+\.[0-9]+(\.[0-9]+)?\z`).MatchString(selinuxRelease) {
		return errors.New(policyRelease + " and " + selinuxRelease + " must name releases")
	}
	work, err := os.MkdirTemp("", "selinux")
	if err != nil {
		return err
	}
	defer os.RemoveAll(work)
	libsepolName, checkpolicyName := "libsepol-"+selinuxRelease, "checkpolicy-"+selinuxRelease
	userspaceURL := "https://github.com/SELinuxProject/selinux/releases/download/v" + selinuxRelease + "/"
	for _, name := range []string{libsepolName + ".tar.gz", checkpolicyName + ".tar.gz"} {
		if err := fetch.ToDirectory(work, userspaceURL+name, userspaceURL+name+".asc"); err != nil {
			return err
		}
		if err := signed.Detached(signingKeys+"selinux.asc", filepath.Join(work, name+".asc"), filepath.Join(work, name)); err != nil {
			return err
		}
	}
	archive := "refpolicy-" + policyRelease + ".tar.bz2"
	signedList := archive + ".sha256.asc"
	// The tag RELEASE_2_20260922 releases refpolicy 2.20260922.
	policyURL := "https://github.com/SELinuxProject/refpolicy/releases/download/RELEASE_" + strings.Replace(policyRelease, ".", "_", 1) + "/"
	if err := fetch.ToDirectory(work, policyURL+archive, policyURL+signedList); err != nil {
		return err
	}
	checksumsFile := filepath.Join(work, "checksums")
	if err := signed.Cleartext(signingKeys+"refpolicy.asc", filepath.Join(work, signedList), checksumsFile); err != nil {
		return err
	}
	checksums, err := os.ReadFile(checksumsFile)
	if err != nil {
		return err
	}
	if err := checkListed(string(checksums), filepath.Join(work, archive)); err != nil {
		return err
	}
	libsepol, err := unpack(work, libsepolName+".tar.gz", libsepolName)
	if err != nil {
		return err
	}
	checkpolicy, err := unpack(work, checkpolicyName+".tar.gz", checkpolicyName)
	if err != nil {
		return err
	}
	policy, err := unpack(work, archive, "refpolicy")
	if err != nil {
		return err
	}
	libsepolSource := filepath.Join(libsepol, "src")
	for _, step := range [][]string{
		{"-C", libsepolSource, "-j" + strconv.Itoa(runtime.NumCPU()), "libsepol.a"},
		{"-C", checkpolicy, "checkpolicy", "LIBSEPOLA=" + filepath.Join(libsepolSource, "libsepol.a"), "CPPFLAGS=-I" + filepath.Join(libsepol, "include")},
	} {
		if err := execute.Run(exec.Command("make", step...)); err != nil {
			return err
		}
	}
	for _, file := range []string{"confined.te", "confined.fc", "confined.if"} {
		content, err := os.ReadFile(filepath.Join("/selinux", file))
		if err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(policy, "policy/modules/system", file), content, 0o644); err != nil {
			return err
		}
	}
	// The policy keeps its contexts as text, which vm-setup and mkfs.erofs read.
	// The options build the policy with multi-category security, as confined.json's labels take, and refuse a
	// permission that the kernel knows and the policy leaves out.
	for _, targets := range [][]string{{"conf"}, {"DESTDIR=" + policyDirectory, "policy", "install"}} {
		command := exec.Command("make", "-C", policy, "CHECKPOLICY="+filepath.Join(checkpolicy, "checkpolicy"), "SEFCONTEXT_COMPILE=true",
			"NAME=refpolicy", "TYPE=mcs", "UBAC=n", "MONOLITHIC=y", "SYSTEMD=n", "DISTRO=", "UNK_PERMS=deny")
		command.Args = append(command.Args, targets...)
		if err := execute.Run(command); err != nil {
			return err
		}
	}
	fileContexts, err := os.ReadFile(policyDirectory + "/etc/selinux/refpolicy/contexts/files/file_contexts")
	if err != nil {
		return err
	}
	return checkInitLabel(string(fileContexts))
}

func main() {
	if err := compile(os.Getenv("refpolicy_version"), os.Getenv("selinux_version")); err != nil {
		os.Stderr.WriteString("compile-selinux-policy: " + err.Error() + "\n")
		os.Exit(1)
	}
}
