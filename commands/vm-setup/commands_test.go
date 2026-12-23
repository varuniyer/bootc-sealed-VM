package main

import (
	"encoding/binary"
	"encoding/hex"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
)

// fakeMachine replaces the functions of machine.go and netlinkExchange, and records each tool run.
type fakeMachine struct {
	files    map[string]string
	outputs  map[string]string
	failures map[string]bool
	written  map[string]string
	runs     []string
	inputs   []string
	replaced []string
	requests [][]byte
}

func installFakeMachine(t *testing.T) *fakeMachine {
	t.Helper()
	m := &fakeMachine{files: map[string]string{}, outputs: map[string]string{}, failures: map[string]bool{}, written: map[string]string{}}
	savedRun, savedOutput, savedReplace := runTool, toolOutput, replaceProcess
	savedRead, savedNumbers, savedResolve, savedGlob, savedExchange := readFile, deviceNumbers, resolveLink, matchingPaths, netlinkExchange
	t.Cleanup(func() {
		runTool, toolOutput, replaceProcess = savedRun, savedOutput, savedReplace
		readFile, deviceNumbers, resolveLink, matchingPaths, netlinkExchange = savedRead, savedNumbers, savedResolve, savedGlob, savedExchange
	})
	// tool records the run of a tool and writes the files that the tool would write.
	tool := func(name string, arguments []string) error {
		line := name + " " + strings.Join(arguments, " ")
		m.runs = append(m.runs, line)
		if m.failures[name] {
			return errors.New(name + ": exit status 1")
		}
		if name == "systemd-repart" {
			for path, content := range m.written {
				m.files[path] = content
			}
		}
		return nil
	}
	runTool = func(input string, name string, arguments ...string) error {
		m.inputs = append(m.inputs, input)
		return tool(name, arguments)
	}
	toolOutput = func(name string, arguments ...string) (string, error) {
		err := tool(name, arguments)
		return m.outputs[name], err
	}
	replaceProcess = func(name string, arguments ...string) error {
		m.replaced = append([]string{name}, arguments...)
		return nil
	}
	readFile = func(path string) ([]byte, error) {
		content, ok := m.files[path]
		if !ok {
			return nil, &fs.PathError{Op: "open", Path: path, Err: fs.ErrNotExist}
		}
		return []byte(content), nil
	}
	deviceNumbers = func(path string) (uint64, uint64, error) {
		if path != "/dev/nvme0n1p2" {
			return 0, 0, errors.New(path + " is not a block device")
		}
		return 259, 2, nil
	}
	resolveLink = func(path string) (string, error) {
		if path != "/sys/dev/block/259:2" {
			return "", fs.ErrNotExist
		}
		return "/sys/devices/pci0000:00/nvme/nvme0/nvme0n1/nvme0n1p2", nil
	}
	return m
}

const keyID = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

// bootDisk sets the fake's disk to the one the first boot finds.
func bootDisk(m *fakeMachine) {
	m.files["/proc/self/mountinfo"] = "20 1 0:30 / / ro,relatime - overlay composefs ro\n31 20 259:2 / /sysroot ro,relatime shared:1 - ext4 /dev/nvme0n1p2 rw\n"
	m.files["/sys/devices/pci0000:00/nvme/nvme0/nvme0n1/nvme0n1p2/partition"] = "2\n"
	m.outputs["sfdisk"] = "label: gpt\ndevice: /dev/nvme0n1\n\n/dev/nvme0n1p1 : start=2048, size=1048576, type=C12A7328-F81F-11D2-BA4B-00A0C93EC93B, name=\"EFI-SYSTEM\"\n/dev/nvme0n1p2 : start=1050624, size=62914560, type=B921B045-1DF0-41C3-AF44-4C6F280D3FAE, name=\"root\"\n"
	m.written["/run/repart-var.crypttab"] = "var UUID=x - tpm2-device=auto,fixate-volume-key=" + keyID + "\n"
}

const varLine = "/dev/nvme0n1p3 : start=63965184, size=8, uuid=y, name=\"var\", attrs=\"GUID:59\"\n"

func tools(runs []string) []string {
	var names []string
	for _, run := range runs {
		name, _, _ := strings.Cut(run, " ")
		names = append(names, name)
	}
	return names
}

func TestRepartVarOnTheFirstBoot(t *testing.T) {
	m := installFakeMachine(t)
	bootDisk(m)
	if err := repartVar(); err != nil {
		t.Fatal(err)
	}
	if want := []string{"sfdisk", "tpm2_getcap", "systemd-repart", "tpm2_nvdefine", "tpm2_nvwrite"}; !slices.Equal(tools(m.runs), want) {
		t.Fatalf("ran %q", m.runs)
	}
	if m.runs[0] != "sfdisk --dump /dev/nvme0n1" || !strings.HasSuffix(m.runs[2], " /dev/nvme0n1") {
		t.Errorf("ran %q", m.runs)
	}
	if input := m.inputs[len(m.inputs)-1]; input != keyID {
		t.Errorf("tpm2_nvwrite read %q", input)
	}
}

func TestRepartVarLeavesTheDiskUnchanged(t *testing.T) {
	for name, test := range map[string]struct {
		prepare func(m *fakeMachine)
		fails   bool
		tools   []string
	}{
		"a later boot":             {func(m *fakeMachine) { m.outputs["tpm2_getcap"] = "- 0x1800000\n"; m.outputs["sfdisk"] += varLine }, false, []string{"sfdisk", "tpm2_getcap"}},
		"var without an index":     {func(m *fakeMachine) { m.outputs["sfdisk"] += varLine }, true, []string{"sfdisk", "tpm2_getcap"}},
		"another index":            {func(m *fakeMachine) { m.outputs["tpm2_getcap"] = "- 0x18000001\n"; m.outputs["sfdisk"] += varLine }, true, []string{"sfdisk", "tpm2_getcap"}},
		"two partitions named var": {func(m *fakeMachine) { m.outputs["sfdisk"] += varLine + strings.Replace(varLine, "p3", "p4", 1) }, true, []string{"sfdisk"}},
		"no /sysroot":              {func(m *fakeMachine) { m.files["/proc/self/mountinfo"] = "" }, true, nil},
		"a whole disk for /sysroot": {func(m *fakeMachine) {
			delete(m.files, "/sys/devices/pci0000:00/nvme/nvme0/nvme0n1/nvme0n1p2/partition")
		}, true, nil},
		"sfdisk fails":         {func(m *fakeMachine) { m.failures["sfdisk"] = true }, true, []string{"sfdisk"}},
		"tpm2_getcap fails":    {func(m *fakeMachine) { m.failures["tpm2_getcap"] = true }, true, []string{"sfdisk", "tpm2_getcap"}},
		"systemd-repart fails": {func(m *fakeMachine) { m.failures["systemd-repart"] = true }, true, []string{"sfdisk", "tpm2_getcap", "systemd-repart"}},
		"no fixated key": {func(m *fakeMachine) {
			m.written["/run/repart-var.crypttab"] = "var UUID=x - tpm2-device=auto\n"
		}, true, []string{"sfdisk", "tpm2_getcap", "systemd-repart"}},
	} {
		t.Run(name, func(t *testing.T) {
			m := installFakeMachine(t)
			bootDisk(m)
			test.prepare(m)
			err := repartVar()
			if (err != nil) != test.fails || !slices.Equal(tools(m.runs), test.tools) {
				t.Errorf("returned %v and ran %q", err, m.runs)
			}
		})
	}
}

func TestUnlockVarPinsTheRecordedKey(t *testing.T) {
	m := installFakeMachine(t)
	bootDisk(m)
	m.outputs["sfdisk"] += varLine
	m.outputs["tpm2_nvread"] = keyID
	if err := unlockVar(); err != nil {
		t.Fatal(err)
	}
	want := []string{"systemd-cryptsetup", "attach", "var", "/dev/nvme0n1p3", "-", "tpm2-device=auto,headless=true,tpm2-signature=/run/systemd.pre-switch-root/tpm2-pcr-signature.json,fixate-volume-key=" + keyID}
	if !slices.Equal(m.replaced, want) {
		t.Errorf("executed %q", m.replaced)
	}
}

func TestUnlockVarWithoutAnIndex(t *testing.T) {
	m := installFakeMachine(t)
	bootDisk(m)
	m.failures["tpm2_nvread"] = true
	if err := unlockVar(); err == nil || m.replaced != nil {
		t.Errorf("returned %v and executed %q", err, m.replaced)
	}
}

// The expected bytes are the requests that iproute2 7.0.0's devlink sent for
// "dev param set pci/0000:00:05.0 name enable_phc value true cmode driverinit" and "dev reload",
// without their sequence numbers and port IDs.
func TestEnablePHCSendsDevlinksRequests(t *testing.T) {
	m := installFakeMachine(t)
	matchingPaths = func(string) ([]string, error) { return []string{"/sys/bus/pci/drivers/ena/0000:00:05.0"}, nil }
	netlinkExchange = func(request []byte) ([]syscall.NetlinkMessage, error) {
		m.requests = append(m.requests, request)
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
	for _, request := range m.requests {
		got = append(got, hex.EncodeToString(append(slices.Clone(request[:8]), request[16:]...)))
	}
	if !slices.Equal(got, want) {
		t.Errorf("sent\n%s", strings.Join(got, "\n"))
	}
}

func TestSetUpImageStops(t *testing.T) {
	for name, test := range map[string]struct {
		label    string
		accounts string
		last     string
	}{
		"the init without its label":       {"system_u:object_r:bin_t:s0\n", "root:*:1:0:99999:7:::\n", "matchpathcon"},
		"a root entry without a password":  {"system_u:object_r:init_exec_t:s0\n", "root::0:0::/root:/bin/sh\n", "lsinitrd"},
		"a root entry that names a shadow": {"system_u:object_r:init_exec_t:s0\n", "root:x:0:0::/root:/bin/sh\n", "lsinitrd"},
		"no root entry":                    {"system_u:object_r:init_exec_t:s0\n", "nobody:*:65534:65534::/:\n", "lsinitrd"},
	} {
		t.Run(name, func(t *testing.T) {
			m := installFakeMachine(t)
			matchingPaths = func(pattern string) ([]string, error) { return []string{strings.Replace(pattern, "*", "one", 1)}, nil }
			m.outputs["matchpathcon"], m.outputs["lsinitrd"] = test.label, test.accounts
			err := setUpImage()
			if names := tools(m.runs); err == nil || names[len(names)-1] != test.last {
				t.Errorf("returned %v and ran %q", err, m.runs)
			}
		})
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
