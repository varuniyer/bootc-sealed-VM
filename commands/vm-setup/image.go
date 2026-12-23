package main

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
)

// walkTrees calls visit with the status of every file under each root, the root included, without
// following symbolic links.
func walkTrees(roots []string, visit func(path string, status *syscall.Stat_t) error) error {
	for _, root := range roots {
		err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			information, err := entry.Info()
			if err != nil {
				return err
			}
			return visit(path, information.Sys().(*syscall.Stat_t))
		})
		if err != nil {
			return err
		}
	}
	return nil
}

func changeMode(path string, mode uint32) error {
	if err := syscall.Chmod(path, mode&0o7777); err != nil {
		return &fs.PathError{Op: "chmod", Path: path, Err: err}
	}
	return nil
}

// removeGroupAndOtherWrite clears the group and other write bits of every file and directory, because a
// umask-002 checkout makes COPY'd files group-writable.
func removeGroupAndOtherWrite(roots []string) error {
	return walkTrees(roots, func(path string, status *syscall.Stat_t) error {
		kind := status.Mode & syscall.S_IFMT
		if (kind != syscall.S_IFREG && kind != syscall.S_IFDIR) || status.Mode&0o022 == 0 {
			return nil
		}
		return changeMode(path, status.Mode&^0o022)
	})
}

// removePrivileges clears the set-uid and set-gid bits and then the file capability of every file, and
// prints each file it changes to the build log. A file capability puts a program in secure-execution
// mode and privileges it without either bit.
func removePrivileges(roots []string) error {
	err := walkTrees(roots, func(path string, status *syscall.Stat_t) error {
		if status.Mode&syscall.S_IFMT != syscall.S_IFREG || status.Mode&(syscall.S_ISUID|syscall.S_ISGID) == 0 {
			return nil
		}
		fmt.Println(path)
		return changeMode(path, status.Mode&^(syscall.S_ISUID|syscall.S_ISGID))
	})
	if err != nil {
		return err
	}
	return walkTrees(roots, func(path string, status *syscall.Stat_t) error {
		if status.Mode&syscall.S_IFMT != syscall.S_IFREG {
			return nil
		}
		const attribute = "security.capability"
		if _, err := syscall.Getxattr(path, attribute, nil); errors.Is(err, syscall.ENODATA) || errors.Is(err, syscall.ENOTSUP) {
			return nil
		} else if err != nil {
			return &fs.PathError{Op: "getxattr", Path: path, Err: err}
		}
		fmt.Println(path)
		if err := syscall.Removexattr(path, attribute); err != nil {
			return &fs.PathError{Op: "removexattr", Path: path, Err: err}
		}
		return nil
	})
}

// setUpImage applies the rootfs stage's build-time mutations.
func setUpImage() error {
	modules, err := matchingPaths("/usr/share/selinux/packages/bootc-sealed-vm/*.pp")
	if err != nil {
		return err
	}
	if len(modules) == 0 {
		return errors.New("the image holds no SELinux module")
	}
	if err := runTool("", "semodule", append([]string{"-n", "-i"}, modules...)...); err != nil {
		return err
	}
	// COPY'd binaries and the paths the modules label need SELinux labels.
	if err := runTool("", "restorecon", "-R", "/usr/bin", "/usr/libexec"); err != nil {
		return err
	}
	// Without this label the init stays in the kernel's domain, and its first step that executes it again fails.
	label, err := toolOutput("matchpathcon", "-n", "/usr/libexec/confined/init")
	if err != nil {
		return err
	}
	if !strings.Contains(label, ":init_exec_t:") {
		return fmt.Errorf("the policy labels the init %q, not init_exec_t", strings.TrimSpace(label))
	}

	if err := runTool("", "groupadd", "-r", "-g", strconv.Itoa(caddyID), "caddy"); err != nil {
		return err
	}
	if err := runTool("", "useradd", "-r", "-u", strconv.Itoa(caddyID), "-g", "caddy", "-d", "/var/lib/caddy", "-s", "/usr/sbin/nologin", "caddy"); err != nil {
		return err
	}

	kernels, err := matchingPaths("/usr/lib/modules/*")
	if err != nil {
		return err
	}
	if len(kernels) != 1 {
		return fmt.Errorf("%d kernels stand in /usr/lib/modules, not one", len(kernels))
	}
	initramfs := kernels[0] + "/initramfs.img"
	if err := runTool("", "dracut", "--force", "--kver", filepath.Base(kernels[0]), initramfs); err != nil {
		return err
	}
	// sulogin opens a shell without a password when the initramfs's root entry has an empty password field.
	accounts, err := toolOutput("lsinitrd", "-f", "etc/passwd", initramfs)
	if err != nil {
		return err
	}
	locked := regexp.MustCompile(`(?m)^root:[*!]:.*$`).FindString(accounts)
	if locked == "" {
		return errors.New("the initramfs holds no locked root entry")
	}
	fmt.Println(locked)
	// The UKI embeds the kernel and initramfs, so they move from /usr/lib/modules to /kernel, where
	// seal.sh's build_uki reads them.
	if err := runTool("", "bootc", "container", "split-kernel-and-rootfs", "--rootfs", "/", "--output", "/kernel"); err != nil {
		return err
	}

	roots := []string{"/usr", "/etc", "/opt"}
	if err := removeGroupAndOtherWrite(roots); err != nil {
		return err
	}
	// Nothing logs in, so no program that switches users or raises privileges has a caller.
	for _, program := range []string{"/usr/bin/su", "/usr/bin/chsh", "/usr/bin/chfn", "/usr/bin/pkexec", "/usr/bin/sudo"} {
		if err := syscall.Unlink(program); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return &fs.PathError{Op: "unlink", Path: program, Err: err}
		}
	}
	// No program the VM runs needs a set-uid bit, a set-gid bit, or a file capability.
	if err := removePrivileges(roots); err != nil {
		return err
	}

	if err := os.Chown("/etc/caddy/Caddyfile", 0, caddyID); err != nil {
		return err
	}
	if err := os.Chmod("/etc/caddy/Caddyfile", 0o640); err != nil {
		return err
	}

	return runTool("", "bootc", "container", "lint")
}
