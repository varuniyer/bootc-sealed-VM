// Package fileattributes makes files in a tree and gives entries their owners, modes, and capabilities.
package fileattributes

import (
	"fmt"
	"io"
	"io/fs"
	"os"
	"syscall"
	"time"
)

// Capability is the extended attribute that holds a file capability.
const Capability = "security.capability"

// Path returns the name under which an open file takes and gives extended attributes.
func Path(file *os.File) string { return fmt.Sprintf("/proc/self/fd/%d", file.Fd()) }

// Set gives the entry its attributes. Only root sets owners and capabilities, and a link takes its owner alone.
func Set(root *os.Root, name string, ownerUser, ownerGroup int, mode fs.FileMode, capability []byte) error {
	privileged := os.Geteuid() == 0
	if privileged {
		if err := root.Lchown(name, ownerUser, ownerGroup); err != nil {
			return err
		}
	}
	if mode&fs.ModeSymlink != 0 {
		return nil
	}
	if err := root.Chmod(name, mode&(fs.ModePerm|fs.ModeSetuid|fs.ModeSetgid|fs.ModeSticky)); err != nil {
		return err
	}
	if !privileged || capability == nil {
		return nil
	}
	// A change of owner clears a file capability, so the capability comes last.
	file, err := root.Open(name)
	if err != nil {
		return err
	}
	defer file.Close()
	return syscall.Setxattr(Path(file), Capability, capability, 0)
}

// Create makes a new regular file with the content and the attributes. The file takes the given
// modification time, because the make program compares those times.
func Create(root *os.Root, name string, content io.Reader, ownerUser, ownerGroup int, mode fs.FileMode, capability []byte, modified time.Time) error {
	file, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	defer file.Close()
	if _, err := io.Copy(file, content); err != nil {
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	if err := Set(root, name, ownerUser, ownerGroup, mode, capability); err != nil {
		return err
	}
	return root.Chtimes(name, time.Time{}, modified)
}
