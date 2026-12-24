package main

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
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
	roots := []string{"/usr", "/etc"}
	if err := removeGroupAndOtherWrite(roots); err != nil {
		return err
	}
	// No program the VM runs needs a set-uid bit, a set-gid bit, or a file capability.
	if err := removePrivileges(roots); err != nil {
		return err
	}
	const caddyfile = "/etc/caddy/Caddyfile"
	if err := os.Chown(caddyfile, 0, caddyID); err != nil {
		return err
	}
	return os.Chmod(caddyfile, 0o640)
}
