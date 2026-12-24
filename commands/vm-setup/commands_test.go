package main

import (
	"encoding/binary"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
)

// The expected bytes are the requests that iproute2 7.0.0's devlink sent for
// "dev param set pci/0000:00:05.0 name enable_phc value true cmode driverinit" and "dev reload",
// without their sequence numbers and port IDs.
func TestEnablePHCSendsDevlinksRequests(t *testing.T) {
	savedGlob, savedExchange := matchingPaths, netlinkExchange
	t.Cleanup(func() { matchingPaths, netlinkExchange = savedGlob, savedExchange })
	var requests [][]byte
	matchingPaths = func(string) ([]string, error) { return []string{"/sys/bus/pci/drivers/ena/0000:00:05.0"}, nil }
	netlinkExchange = func(request []byte) ([]syscall.NetlinkMessage, error) {
		requests = append(requests, request)
		// The controller's reply holds the generic header, the family's name, and its number, 20.
		data := append([]byte{1, 2, 0, 0}, textAttribute(controlFamilyName, "devlink")...)
		data = append(data, attribute(controlFamilyID, binary.NativeEndian.AppendUint16(nil, 20))...)
		return []syscall.NetlinkMessage{{Data: data}}, nil
	}
	if err := enablePHC(); err != nil {
		t.Fatal(err)
	}
	want := []string{
		"2000000010000500030100000c0002006465766c696e6b00",
		"540000001400050027010000080001007063690011000200303030303a30303a30352e30000000000f005100656e61626c655f70686300000500570001000000050053000600000004005600",
		"300000001400050025010000080001007063690011000200303030303a30303a30352e3000000000",
	}
	var got []string
	for _, request := range requests {
		got = append(got, hex.EncodeToString(append(slices.Clone(request[:8]), request[16:]...)))
	}
	if !slices.Equal(got, want) {
		t.Errorf("sent\n%s", strings.Join(got, "\n"))
	}
}

func TestImagePassesOverATree(t *testing.T) {
	root := t.TempDir()
	file, directory, link := filepath.Join(root, "file"), filepath.Join(root, "directory"), filepath.Join(root, "link")
	if err := errors.Join(os.WriteFile(file, nil, 0o600), os.Mkdir(directory, 0o700), os.Symlink("file", link),
		syscall.Chmod(file, 0o6775), syscall.Chmod(directory, 0o3777)); err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(removeGroupAndOtherWrite([]string{root}), removePrivileges([]string{root})); err != nil {
		t.Fatal(err)
	}
	// A directory keeps its set-gid and sticky bits.
	for path, want := range map[string]uint32{file: 0o755, directory: 0o3755} {
		var status syscall.Stat_t
		if err := syscall.Stat(path, &status); err != nil || status.Mode&0o7777 != want {
			t.Errorf("%s has mode %o, want %o (%v)", path, status.Mode&0o7777, want, err)
		}
	}
}
