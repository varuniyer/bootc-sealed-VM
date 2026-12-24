package main

import "os"

// setUpRootfs applies the build-time mutations of Containerfile.go-build's rootfs stage.
func setUpRootfs() error {
	roots := []string{"/usr", "/etc"}
	if err := removeGroupAndOtherWrite(roots); err != nil {
		return err
	}
	// Each program the VM runs works without a set-uid bit, a set-gid bit, or a file capability.
	if err := removePrivileges(roots); err != nil {
		return err
	}
	const caddyfile = "/etc/caddy/Caddyfile"
	if err := os.Chown(caddyfile, 0, caddyID); err != nil {
		return err
	}
	return os.Chmod(caddyfile, 0o640)
}
