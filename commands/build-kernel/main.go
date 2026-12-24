// Command build-kernel runs in the kernel stage. It takes kernel.org's release of the version that kernel_version
// names only under a stable maintainer's signature, builds it, and keeps the tree for each release to relink.
package main

import (
	"cmp"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"syscall"

	"commands/execute"
	"commands/kconfig"
	"commands/signed"
)

const (
	// deploymentFragment holds the deployment's options over upstream's.
	deploymentFragment = "/kernel/config-fragment"
	// kernelTreeDirectory is the path of the built kernel tree, which each release's relink mounts at the same path.
	kernelTreeDirectory = "/kernel-tree"
	// nobody is the user and group ID of an account apart from the builder's.
	nobody = 65534
)

// makeLLVM builds with the kernel.org toolchain that fetch-llvm unpacks.
var makeLLVM = []string{"make", "LLVM=/llvm/bin/"}

// releasePattern matches a stable or mainline release, and keeps the argument from naming another file of the server.
var releasePattern = regexp.MustCompile(`\A([0-9]+)\.([0-9]+)(?:\.([0-9]+))?\z`)

// asNobody runs the command in the tree as nobody, which keeps the kernel's build scripts from changing the builder's tools.
func asNobody(commandLine ...string) error {
	command := exec.Command(commandLine[0], commandLine[1:]...)
	command.SysProcAttr = &syscall.SysProcAttr{Credential: &syscall.Credential{Uid: nobody, Gid: nobody}}
	command.Dir = kernelTreeDirectory
	command.Env = append(os.Environ(), "HOME=/nonexistent")
	return execute.Run(command)
}

// checkVersion fails unless the tree's Makefile states the release, because the signature covers the tar alone and
// a server can offer an older signed one under a newer name.
func checkVersion(makefile string, parts []string) error {
	stated := map[string]string{}
	for _, line := range strings.Split(makefile, "\n") {
		if fields := strings.Fields(line); len(fields) >= 2 && fields[1] == "=" {
			if _, found := stated[fields[0]]; !found {
				stated[fields[0]] = strings.Join(fields[2:], "")
			}
		}
	}
	for name, want := range map[string]string{"VERSION": parts[1], "PATCHLEVEL": parts[2], "SUBLEVEL": cmp.Or(parts[3], "0"), "EXTRAVERSION": ""} {
		if value, found := stated[name]; !found || value != want {
			return fmt.Errorf("the tree states %s %q in place of the %q of release %s", name, value, want, parts[0])
		}
	}
	return nil
}

// checkFragment fails unless the configuration holds each option of the fragment, where "is not set" also holds
// for an option that the configuration lacks.
func checkFragment(configurationFile, fragmentFile string) error {
	configuration, err := os.ReadFile(configurationFile)
	if err != nil {
		return err
	}
	fragment, err := os.ReadFile(fragmentFile)
	if err != nil {
		return err
	}
	held := map[string]string{}
	for _, line := range strings.Split(string(configuration), "\n") {
		if name, value, set := strings.Cut(line, "="); set {
			held[name] = value
		}
	}
	for _, line := range strings.Split(string(fragment), "\n") {
		name, stated := kconfig.Option(line)
		if !stated {
			continue
		}
		current, present := held[name]
		if _, value, set := strings.Cut(line, "="); set {
			if !present || current != value {
				return fmt.Errorf("the configuration holds %s=%s in place of %s", name, current, value)
			}
		} else if present {
			return fmt.Errorf("the configuration sets %s, which the fragment leaves off", name)
		}
	}
	return nil
}

func build(release string) error {
	parts := releasePattern.FindStringSubmatch(release)
	if parts == nil {
		return errors.New(release + " must name a kernel release")
	}
	directory, err := os.MkdirTemp("", "kernel")
	if err != nil {
		return err
	}
	defer os.RemoveAll(directory)
	tar, err := signed.Tar("/signing-keys/linux.asc", "https://cdn.kernel.org/pub/linux/kernel/v"+parts[1]+".x/linux-"+release+".tar.xz", directory)
	if err != nil {
		return err
	}
	if err := os.Mkdir(kernelTreeDirectory, 0o755); err != nil {
		return err
	}
	if err := execute.Run(exec.Command("tar", "-xf", tar, "-C", kernelTreeDirectory, "--strip-components=1", "--no-same-owner")); err != nil {
		return err
	}
	// The tar takes 1.5 GiB that the build needs.
	if err := os.Remove(tar); err != nil {
		return err
	}
	makefile, err := os.ReadFile(kernelTreeDirectory + "/Makefile")
	if err != nil {
		return err
	}
	if err := checkVersion(string(makefile), parts); err != nil {
		return err
	}
	if err := execute.Run(exec.Command("chown", "-R", "nobody:", kernelTreeDirectory)); err != nil {
		return err
	}
	// virt.config leaves out the platforms of other boards, and hardening.config sets upstream's hardening options.
	if err := asNobody(append(makeLLVM, "defconfig", "virt.config", "hardening.config")...); err != nil {
		return err
	}
	configuration := kernelTreeDirectory + "/.config"
	// make rewrote .config, which keeps nobody as its owner.
	if err := kconfig.MergeFiles(configuration, deploymentFragment, configuration); err != nil {
		return err
	}
	if err := asNobody(append(makeLLVM, "olddefconfig")...); err != nil {
		return err
	}
	// olddefconfig drops an option whose dependencies are unmet.
	if err := checkFragment(configuration, deploymentFragment); err != nil {
		return err
	}
	for _, step := range [][]string{
		append(makeLLVM, "-j"+strconv.Itoa(runtime.NumCPU()), "Image", "modules"),
		append(makeLLVM, "INSTALL_MOD_PATH="+kernelTreeDirectory+"/installed/usr", "INSTALL_MOD_STRIP=1", "modules_install"),
		// The signing key has signed the modules, so the tree keeps the certificate alone.
		{"openssl", "x509", "-in", "certs/signing_key.pem", "-out", "certs/certificate.pem"},
		{"cp", "certs/certificate.pem", "certs/signing_key.pem"},
		{"cp", ".config", "base.config"},
	} {
		if err := asNobody(step...); err != nil {
			return err
		}
	}
	return nil
}

func main() {
	// no_new_privs holds for the programs that this thread starts, so the goroutine stays on the thread.
	runtime.LockOSThread()
	var err error
	// 38 is prctl's PR_SET_NO_NEW_PRIVS.
	if _, _, errno := syscall.Syscall(syscall.SYS_PRCTL, 38, 1, 0); errno != 0 {
		err = fmt.Errorf("prctl: %w", errno)
	} else {
		err = build(os.Getenv("kernel_version"))
	}
	if err != nil {
		os.Stderr.WriteString("build-kernel: " + err.Error() + "\n")
		os.Exit(1)
	}
}
