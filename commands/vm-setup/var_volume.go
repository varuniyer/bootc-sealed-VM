package main

import (
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// volumeKeyIDIndex is the TPM NV index that holds the ID of /var's volume key, spelled as tpm2_getcap
// prints it. Only code that runs in the VM can write the TPM, so a writer of the disk cannot change the ID.
const volumeKeyIDIndex = "0x1800000"

// systemd-stub passes the PCR key's public half and the PCR 11 signature to the initramfs, which copies them to
// /run/systemd. systemd renames that directory as it switches to an init other than itself.
const pcrDirectory = "/run/systemd.pre-switch-root"

// rootDisk returns the kernel's name of the disk that holds the root partition. The root mount is
// composefs, backed by no block device, so the partition is the source of /sysroot's mount.
func rootDisk() (string, error) {
	mounts, ok := readFile("/proc/self/mountinfo")
	if !ok {
		return "", errors.New("/proc/self/mountinfo could not be read")
	}
	source, mounted := "", false
	for _, line := range strings.Split(mounts, "\n") {
		// The mount point is the fifth field, and the source is the second field after the "-".
		// A later line's mount covers an earlier one at the same point.
		fields := strings.Fields(line)
		separator := slices.Index(fields, "-")
		if separator > 4 && len(fields) > separator+2 && fields[4] == "/sysroot" {
			source, mounted = fields[separator+2], true
		}
	}
	if !mounted {
		return "", errors.New("/sysroot is not mounted")
	}
	major, minor, err := deviceNumbers(source)
	if err != nil {
		return "", err
	}
	device, err := resolveLink("/sys/dev/block/" + strconv.FormatUint(major, 10) + ":" + strconv.FormatUint(minor, 10))
	if err != nil {
		return "", err
	}
	// Only a partition's directory in sysfs holds the file partition, and it lies in its disk's directory.
	if _, ok := readFile(device + "/partition"); !ok {
		return "", fmt.Errorf("%s, the source of /sysroot, must be a partition", source)
	}
	return filepath.Base(filepath.Dir(device)), nil
}

// findVar returns the disk that holds the root partition and that disk's partition named var, and
// exists is false until systemd-repart creates it. sfdisk reads the disk itself, so the result is
// independent of udev.
func findVar() (disk, partition string, exists bool, err error) {
	disk, err = rootDisk()
	if err != nil {
		return "", "", false, err
	}
	partitions, err := toolOutput("sfdisk", "--dump", "/dev/"+disk)
	if err != nil {
		return "", "", false, err
	}
	// sfdisk's dump writes each quote, backslash, and byte outside printable ASCII in a name as \xHH, so
	// only the name var appears as name="var".
	lines := regexp.MustCompile(`(?m)^([^ \n]+) : .*, name="var"(,|$)`).FindAllStringSubmatch(partitions, -1)
	switch len(lines) {
	case 0:
		return disk, "", false, nil
	case 1:
		return disk, lines[0][1], true, nil
	}
	return "", "", false, fmt.Errorf("/dev/%s holds more than one partition named var", disk)
}

// repartVar creates /var on the first boot and records its volume key's ID in the TPM.
func repartVar() error {
	disk, partition, exists, err := findVar()
	if err != nil {
		return err
	}
	// The first boot defines the index after it creates /var, so every later boot stops here.
	indices, err := toolOutput("tpm2_getcap", "handles-nv-index")
	if err != nil {
		return err
	}
	if slices.Contains(strings.Split(indices, "\n"), "- "+volumeKeyIDIndex) {
		return nil
	}
	// Only the volume this boot creates has a key that no writer of the disk chose.
	if exists {
		return fmt.Errorf("%s exists and the TPM holds no volume key ID, so this boot creates no /var", partition)
	}
	// PCR 7 records the Secure Boot state and certificate, and PCR 12 every option, credential, and addon a boot
	// passes to the UKI from outside it, so /var stays locked under a change to either. The PCR 11 policy admits any
	// UKI whose PCR 11 values the PCR key signed.
	const crypttab = "/run/repart-var.crypttab"
	err = runTool("", "systemd-repart", "--dry-run=no", "--tpm2-device=auto", "--tpm2-pcrs=7+12", "--tpm2-public-key="+pcrDirectory+"/tpm2-pcr-public-key.pem", "--tpm2-public-key-pcrs=11", "--generate-crypttab="+crypttab, "/dev/"+disk)
	if err != nil {
		return err
	}
	// systemd-repart adds fixate-volume-key= to the crypttab only for a volume it formatted in this run.
	entries, ok := readFile(crypttab)
	if !ok {
		return errors.New(crypttab + " could not be read")
	}
	keyIDs := regexp.MustCompile(`(?m)^var .*fixate-volume-key=([0-9a-f]{64})$`).FindAllStringSubmatch(entries, -1)
	if len(keyIDs) != 1 {
		return fmt.Errorf("%s holds %d entries of var with a fixate-volume-key=, not one", crypttab, len(keyIDs))
	}
	err = runTool("", "tpm2_nvdefine", "--hierarchy=o", "--size=64", "--attributes=ownerread|ownerwrite", volumeKeyIDIndex)
	if err != nil {
		return err
	}
	return runTool(string(keyIDs[0][1]), "tpm2_nvwrite", "--hierarchy=o", "--input=-", volumeKeyIDIndex)
}

func unlockVar() error {
	disk, partition, exists, err := findVar()
	if err != nil {
		return err
	}
	if !exists {
		return fmt.Errorf("/dev/%s holds no partition named var", disk)
	}
	keyID, err := toolOutput("tpm2_nvread", "--hierarchy=o", "--size=64", volumeKeyIDIndex)
	if err != nil {
		return err
	}
	// The NitroTPM holds the volume's only key, so headless=true makes an unlock it refuses fail at once.
	// fixate-volume-key= refuses every volume but the one whose key's ID repartVar recorded in the TPM.
	return replaceProcess("systemd-cryptsetup", "attach", "var", partition, "-",
		"tpm2-device=auto,headless=true,tpm2-signature="+pcrDirectory+"/tpm2-pcr-signature.json,fixate-volume-key="+strings.TrimRight(keyID, "\n"))
}
