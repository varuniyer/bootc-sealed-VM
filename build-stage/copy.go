package main

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"syscall"

	"build-stage/fileattributes"
)

type ownerIDs struct {
	User  int `json:"user"`
	Group int `json:"group"`
}

// A copier writes into one tree. A nil owner keeps each source's owner. links maps a source's inode to
// the first target that holds it, so that hard links stay links.
type copier struct {
	sourceRoot, targetRoot *os.Root
	owner                  *ownerIDs
	links                  map[uint64]string
}

// copy places the source at the target. A directory's contents merge into the target directory.
func (c copier) copy(source, target string) error {
	info, err := c.sourceRoot.Lstat(source)
	if err != nil {
		return err
	}
	status := info.Sys().(*syscall.Stat_t)
	owner := ownerIDs{int(status.Uid), int(status.Gid)}
	if c.owner != nil {
		owner = *c.owner
	}
	existing, err := c.targetRoot.Lstat(target)
	exists := err == nil
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if info.IsDir() {
		// A link to a directory in the target, such as /bin, receives the directory's contents.
		if followed, err := c.targetRoot.Stat(target); err != nil || !followed.IsDir() {
			if exists {
				if err := c.targetRoot.Remove(target); err != nil {
					return err
				}
			}
			if err := c.targetRoot.Mkdir(target, 0o700); err != nil {
				return err
			}
		}
		directory, err := c.sourceRoot.Open(source)
		if err != nil {
			return err
		}
		names, err := directory.Readdirnames(-1)
		directory.Close()
		if err != nil {
			return err
		}
		for _, name := range names {
			if err := c.copy(path.Join(source, name), path.Join(target, name)); err != nil {
				return err
			}
		}
		// The target's root keeps its own attributes.
		if target == "." || (exists && existing.Mode()&fs.ModeSymlink != 0) {
			return nil
		}
		return fileattributes.Set(c.targetRoot, target, owner.User, owner.Group, info.Mode(), nil)
	}
	if exists {
		if err := c.targetRoot.RemoveAll(target); err != nil {
			return err
		}
	}
	if first, ok := c.links[status.Ino]; ok {
		return c.targetRoot.Link(first, target)
	}
	if status.Nlink > 1 {
		c.links[status.Ino] = target
	}
	switch mode := info.Mode(); {
	case mode.Type() == fs.ModeSymlink:
		link, err := c.sourceRoot.Readlink(source)
		if err != nil {
			return err
		}
		if err := c.targetRoot.Symlink(link, target); err != nil {
			return err
		}
		return fileattributes.Set(c.targetRoot, target, owner.User, owner.Group, info.Mode(), nil)
	case mode.IsRegular():
		sourceFile, err := c.sourceRoot.Open(source)
		if err != nil {
			return err
		}
		defer sourceFile.Close()
		var capability []byte
		value := make([]byte, 64)
		if size, err := syscall.Getxattr(fileattributes.Path(sourceFile), fileattributes.Capability, value); err == nil {
			capability = value[:size]
		} else if !errors.Is(err, syscall.ENODATA) && !errors.Is(err, syscall.ENOTSUP) {
			return err
		}
		return fileattributes.Create(c.targetRoot, target, sourceFile, owner.User, owner.Group, info.Mode(), capability, info.ModTime())
	default:
		return fmt.Errorf("The entry %s has the type %s, and a copy takes files, directories, and links.", source, info.Mode().Type())
	}
}
