package main

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
)

// makeDirectory makes the directory and its missing parents, and sets its mode, whether or not it
// existed. An ID of -1 keeps the directory's own.
func makeDirectory(path string, mode uint32, user, group int) error {
	if err := os.MkdirAll(path, 0o755); err != nil {
		return err
	}
	if err := os.Chown(path, user, group); err != nil {
		return err
	}
	// syscall.Chmod sets the sticky bit of mode as written, which os.Chmod's FileMode does not.
	if err := syscall.Chmod(path, mode); err != nil {
		return &fs.PathError{Op: "chmod", Path: path, Err: err}
	}
	return nil
}

// makeLink makes path a symbolic link to target in place of any file or link there.
func makeLink(target string, path string) error {
	if err := syscall.Unlink(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return &fs.PathError{Op: "unlink", Path: path, Err: err}
	}
	return os.Symlink(target, path)
}

// chownTree sets the owner of the tree at path to the user and group, each symbolic link itself and not its target.
func chownTree(path string, user, group int) error {
	return filepath.WalkDir(path, func(entry string, _ fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		return os.Lchown(entry, user, group)
	})
}

// makeVarDirectories makes what programs expect under /var, which the first boot finds empty, and the services' directories.
func makeVarDirectories() error {
	for _, directory := range []struct {
		path        string
		mode        uint32
		user, group int
	}{
		{"/var/lib", 0o755, -1, -1},
		{"/var/log", 0o755, -1, -1},
		{"/run/lock", 0o755, -1, -1},
		{"/run/caddy", 0o755, -1, -1},
		{"/run/tailscaled-environment", 0o755, -1, -1},
		{"/var/tmp", 0o1777, -1, -1},
		{"/var/lib/boot-configuration", 0o700, -1, -1},
		{"/run/boot-configuration", 0o700, -1, -1},
		// tailscaled owns its state and its socket's directory, which the root scripts that connect to the
		// socket can enter. Its group alone enters the directory of the sockets that confined makes for the servers.
		{"/run/tailscale", 0o755, tailscaleID, tailscaleID},
		{"/var/lib/tailscale", 0o700, tailscaleID, tailscaleID},
		{"/run/tailnet-backends", 0o710, -1, tailscaleID},
		{"/var/lib/caddy", 0o700, -1, -1},
		// Only root, which update runs as, reaches the socket of release-fetcher in this directory.
		{"/run/release-fetcher", 0o700, -1, -1},
	} {
		if err := makeDirectory(directory.path, directory.mode, directory.user, directory.group); err != nil {
			return err
		}
	}
	if err := makeLink("../run", "/var/run"); err != nil {
		return err
	}
	if err := makeLink("../run/lock", "/var/lock"); err != nil {
		return err
	}
	// Every boot sets the owners and labels, so an image update that changes the SELinux policy leaves each file readable.
	if err := chownTree("/var/lib/tailscale", tailscaleID, tailscaleID); err != nil {
		return err
	}
	if err := chownTree("/var/lib/caddy", caddyID, caddyID); err != nil {
		return err
	}
	if !relabelTrees("/var") {
		return errors.New("relabeling /var failed")
	}
	return nil
}
