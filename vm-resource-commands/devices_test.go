package resources

import (
	"strconv"
	"testing"
)

func addressOf(devices []deviceEntry, name string) string {
	for i := 0; i < len(devices); i++ {
		if devices[i].Name == name {
			return devices[i].Address
		}
	}
	return ""
}

func TestWithDevice(t *testing.T) {
	var devices []deviceEntry
	devices, changed, failure := withDevice(devices, "laptop", "key-laptop", "h", true)
	if failure != "" || !changed || addressOf(devices, "laptop") != "10.0.0.2" {
		t.Fatalf("the first operator device: %v %q %+v", changed, failure, devices)
	}
	devices, changed, failure = withDevice(devices, "phone", "key-phone", "h", false)
	if failure != "" || !changed || addressOf(devices, "phone") != "10.0.1.0" {
		t.Fatalf("the first other device: %v %q %+v", changed, failure, devices)
	}
	if _, changed, failure := withDevice(devices, "phone", "key-phone", "h", false); failure != "" || changed {
		t.Fatalf("the rerun: %v %q", changed, failure)
	}
	rekeyed, changed, failure := withDevice(devices, "phone", "key-phone", "g", false)
	if failure != "" || !changed || addressOf(rekeyed, "phone") != "10.0.1.0" {
		t.Fatalf("a new preshared key: %v %q %+v", changed, failure, rekeyed)
	}
	devices = append(devices[:0:0], devices[1:]...)
	devices, _, failure = withDevice(devices, "tablet", "key-tablet", "h", true)
	if failure != "" || addressOf(devices, "tablet") != "10.0.0.2" {
		t.Fatalf("the address of a removed device: %q %+v", failure, devices)
	}
	devices = append(devices, deviceEntry{Name: "held", PublicKey: "key-held", Address: "10.0.0.3"})
	devices, _, failure = withDevice(devices, "laptop", "key-laptop", "h", true)
	if failure != "" || addressOf(devices, "laptop") != "10.0.0.4" {
		t.Fatalf("the lowest free address: %q %+v", failure, devices)
	}
	for name, attempt := range map[string]func() string{
		"a name with another key":   func() string { _, _, f := withDevice(devices, "phone", "key-other", "h", false); return f },
		"a name in the other range": func() string { _, _, f := withDevice(devices, "phone", "key-phone", "h", true); return f },
		"a key another name holds":  func() string { _, _, f := withDevice(devices, "watch", "key-phone", "h", false); return f },
	} {
		if attempt() == "" {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestWithDeviceFullRange(t *testing.T) {
	var devices []deviceEntry
	for host := 2; host <= 254; host++ {
		address := "10.0.0." + strconv.Itoa(host)
		devices = append(devices, deviceEntry{Name: address, PublicKey: "key-" + address, Address: address})
	}
	devices, _, failure := withDevice(devices, "last", "key-last", "h", true)
	if failure != "" || addressOf(devices, "last") != "10.0.0.255" {
		t.Fatalf("the last operator address: %q %+v", failure, addressOf(devices, "last"))
	}
	if _, _, failure := withDevice(devices, "laptop", "key-laptop", "h", true); failure == "" {
		t.Fatal("a full operator range accepted a device")
	}
	if devices, _, failure := withDevice(devices, "phone", "key-phone", "h", false); failure != "" || addressOf(devices, "phone") != "10.0.1.0" {
		t.Fatalf("a full operator range refused another device: %q", failure)
	}
}
