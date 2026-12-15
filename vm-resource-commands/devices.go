package resources

import (
	"commands"
	"encoding/binary"
	"encoding/hex"
	"net/netip"
	"slices"
	"vm-resources/machine"
	"vm-resources/parameters"
)

// deviceEntry is one entry of the wireguard-devices parameter, which maps each device's name to its
// key, the SHA-256 of the preshared key sent to the VM, and its tunnel address, and which
// wireguard-peers reads every minute.
type deviceEntry struct {
	Name               string
	PublicKey          string
	PresharedKeySHA256 string
	Address            string
}

// Operator devices take addresses from 10.0.0.2 to 10.0.0.255, inside the 10.0.0.0/24 that
// nftables.conf admits to port 25, and other devices in the rest of 10.0.0.0/16. The VM holds
// 10.0.0.1.
const (
	firstOperatorDeviceAddress uint32 = 0x0A000002
	lastOperatorDeviceAddress  uint32 = 0x0A0000FF
)

// formatIPv4 returns address as four decimal numbers joined by '.'.
func formatIPv4(address uint32) string {
	return netip.AddrFrom4([4]byte(binary.BigEndian.AppendUint32(nil, address))).String()
}

// addressInRange reports whether address is an IPv4 address from first to last.
func addressInRange(address string, first uint32, last uint32) bool {
	parsed, err := netip.ParseAddr(address)
	if err != nil || !parsed.Is4() {
		return false
	}
	octets := parsed.As4()
	number := binary.BigEndian.Uint32(octets[:])
	return first <= number && number <= last
}

// withEntry returns devices, which are in the order of their names' bytes, with entry in place of
// the entry of its name, or added at its place in that order. It leaves devices unchanged.
func withEntry(devices []deviceEntry, entry deviceEntry) []deviceEntry {
	var updated []deviceEntry
	placed := false
	for i := 0; i < len(devices); i++ {
		if !placed && devices[i].Name >= entry.Name {
			updated = append(updated, entry)
			placed = true
			if devices[i].Name == entry.Name {
				continue
			}
		}
		updated = append(updated, devices[i])
	}
	if !placed {
		updated = append(updated, entry)
	}
	return updated
}

// withDevice returns devices with the device name added at the lowest free address of its range, and
// whether that changed devices. A name that holds publicKey in the same range takes presharedKeySHA256,
// and it refuses a name that holds another key or range and a new name whose key another entry holds.
func withDevice(devices []deviceEntry, name string, publicKey string, presharedKeySHA256 string, operator bool) ([]deviceEntry, bool, string) {
	first, last := uint32(0x0A000100), uint32(0x0A00FFFF)
	if operator {
		first, last = firstOperatorDeviceAddress, lastOperatorDeviceAddress
	}
	for i := 0; i < len(devices); i++ {
		if devices[i].Name == name {
			if devices[i].PublicKey != publicKey || !addressInRange(devices[i].Address, first, last) {
				return devices, false, "the device " + name + " already holds another key or range. Remove it first with ./vm-resources remove-device " + name
			}
			if devices[i].PresharedKeySHA256 == presharedKeySHA256 {
				return devices, false, ""
			}
			return withEntry(devices, deviceEntry{Name: name, PublicKey: publicKey, PresharedKeySHA256: presharedKeySHA256, Address: devices[i].Address}), true, ""
		}
	}
	for i := 0; i < len(devices); i++ {
		if devices[i].PublicKey == publicKey {
			return devices, false, "the device " + devices[i].Name + " already holds this key"
		}
	}
	for address := first; address <= last; address++ {
		candidate := formatIPv4(address)
		if !slices.ContainsFunc(devices, func(device deviceEntry) bool { return device.Address == candidate }) {
			return withEntry(devices, deviceEntry{Name: name, PublicKey: publicKey, PresharedKeySHA256: presharedKeySHA256, Address: candidate}), true, ""
		}
	}
	return devices, false, "every address from " + formatIPv4(first) + " to " + formatIPv4(last) + " is taken"
}

// parseDevices returns the entries of a wireguard-devices value, in the order of their names'
// bytes. A null value or device holds no member, and a repeated name keeps its last device.
func parseDevices(value string) ([]deviceEntry, string) {
	var devices []deviceEntry
	refusal := "the " + parameters.WireguardDevices + " parameter is no JSON object of device objects"
	start, ok := commands.DocumentStart(value)
	if !ok {
		return devices, refusal
	}
	entries, ok := commands.ObjectEntries(value, start)
	if !ok {
		return devices, refusal
	}
	for i := 0; i < len(entries); i++ {
		members, ok := commands.ObjectEntries(value, entries[i].Start)
		if !ok {
			return devices, refusal
		}
		publicKey, ok1 := commands.EntryString(value, members, "public_key")
		presharedKeySHA256, ok2 := commands.EntryString(value, members, "preshared_key_sha256")
		address, ok3 := commands.EntryString(value, members, "address")
		if !ok1 || !ok2 || !ok3 {
			return devices, refusal
		}
		devices = withEntry(devices, deviceEntry{Name: entries[i].Key, PublicKey: publicKey, PresharedKeySHA256: presharedKeySHA256, Address: address})
	}
	return devices, ""
}

// renderDevices returns devices, which are in the order of their names' bytes, as a
// wireguard-devices value.
func renderDevices(devices []deviceEntry) string {
	out := []byte{'{'}
	for i := 0; i < len(devices); i++ {
		if i > 0 {
			out = append(out, ',')
		}
		out = commands.AppendQuoted(out, devices[i].Name)
		out = commands.AppendQuoted(append(out, `:{"public_key":`...), devices[i].PublicKey)
		out = commands.AppendQuoted(append(out, `,"preshared_key_sha256":`...), devices[i].PresharedKeySHA256)
		out = commands.AppendQuoted(append(out, `,"address":`...), devices[i].Address)
		out = append(out, '}')
	}
	return string(append(out, '}'))
}

// fetchDevices returns the wireguard-devices parameter's entries under path, none while it is
// missing.
func fetchDevices(path string) ([]deviceEntry, string) {
	value, found, failure := parameters.Fetch(path, parameters.WireguardDevices)
	if failure != "" || !found {
		return nil, failure
	}
	return parseDevices(value)
}

// putDevices writes devices to the wireguard-devices parameter under path. Each key is public, so
// the parameter is a String.
func putDevices(path string, devices []deviceEntry) string {
	return parameters.Put(path, parameters.WireguardDevices, renderDevices(devices), false, false)
}

// addDevice adds the device to wireguard-devices, after a new preshared key joins pending-secrets,
// and prints its tunnel address. The VM admits the device once a boot has stored the key, so a
// running VM reboots while the key is pending, which also finishes a stopped run.
func (env environment) addDevice(name string, publicKey string, presharedKey string, operator bool) string {
	path := env.settings.VMParameterPath
	devices, failure := fetchDevices(path)
	if failure != "" {
		return failure
	}
	added, changed, failure := withDevice(devices, name, publicKey, hex.EncodeToString(machine.SHA256([]byte(presharedKey))), operator)
	if failure != "" {
		return failure
	}
	vmInstanceID, vmFound, failure := findVM()
	if failure != "" {
		return failure
	}
	// A changed device makes its key pending, and a stopped run may have left it pending. The reboot
	// connects to the tunnel name, so the check precedes every write.
	reboot := vmFound && changed
	if vmFound && !changed {
		pending, failure := parameters.FetchPendingSecrets(path)
		if failure != "" {
			return failure
		}
		pendingKey, keyPending := valueOf(pending, commands.PresharedKeyPrefix+name)
		reboot = keyPending && pendingKey == presharedKey
	}
	if reboot {
		_, failure = env.fetchTunnelName()
		if failure != "" {
			return failure
		}
	}
	if changed {
		_, failure = parameters.AddPendingSecrets(path, []machine.KeyValue{{Key: commands.PresharedKeyPrefix + name, Value: presharedKey}})
		if failure != "" {
			return failure
		}
		failure = putDevices(path, added)
		if failure != "" {
			return failure
		}
	}
	address := ""
	for i := 0; i < len(added); i++ {
		if added[i].Name == name {
			address = added[i].Address
		}
	}
	machine.WriteStdout(address + "/32\n")
	if !reboot {
		return ""
	}
	return env.rebootVM(vmInstanceID)
}
