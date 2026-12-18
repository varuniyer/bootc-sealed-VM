package commands

import (
	"encoding/base64"
	"math/rand"
	"net/netip"
	"slices"
	"strings"
	"testing"
)

// syncSetup holds what the VM provides to one run of Sync.
type syncSetup struct {
	devices       string
	presharedKeys string
	jobAnswer     string
	priorJobs     string
	queryFails    bool
}

func runSync(t *testing.T, s syncSetup) (*fakeMachine, bool) {
	t.Helper()
	return wireguardMachine(t, s), Sync()
}

func wireguardMachine(t *testing.T, s syncSetup) *fakeMachine {
	t.Helper()
	m := installFakeMachine(t)
	m.parameters["wireguard-devices"] = s.devices
	m.files[presharedKeysPath] = s.presharedKeys
	m.files[privateKeyPath] = testKey(1)
	m.environment["WIREGUARD_PORT"] = "51820"
	m.psqlAnswer = s.jobAnswer
	m.psqlOK = !s.queryFails
	if s.priorJobs != "" {
		m.files[jobPeersPath] = s.priorJobs
	}
	return m
}

func peerBlock(publicKey string, presharedKey string, address string) string {
	return "[Peer]\nPublicKey = " + publicKey + "\nPresharedKey = " + presharedKey + "\nAllowedIPs = " + address + "/32\n"
}

func interfaceBlock() string {
	return interfaceBlockAt("51820")
}

func interfaceBlockAt(port string) string {
	return "[Interface]\nPrivateKey = " + testKey(1) + "\nListenPort = " + port + "\n"
}

func devicesJSON(entries ...string) string {
	return "{" + strings.Join(entries, ",") + "}"
}

func device(name string, publicKey string, address string) string {
	return `"` + name + `":{"public_key":"` + publicKey + `","address":"` + address + `"}`
}

func jobJSON(block string, jobNumber string, publicKey string, presharedKey string) string {
	return `{"block":` + block + `,"job_number":` + jobNumber + `,"public_key":"` + publicKey + `","preshared_key":"` + presharedKey + `"}`
}

func TestSyncAppliesDevicesThenJobs(t *testing.T) {
	devices := devicesJSON(device("alice", testKey(10), "10.0.0.2"), device("bob", testKey(11), "10.0.1.7"))
	preshared := `{"alice":"` + testKey(20) + `","bob":"` + testKey(21) + `"}`
	answer := "[" + jobJSON("5", "258", testKey(30), testKey(31)) + "]"
	m, ok := runSync(t, syncSetup{devices: devices, presharedKeys: preshared, jobAnswer: answer})
	if !ok {
		t.Fatalf("Sync failed, logs %v", m.logs)
	}
	deviceBlocks := peerBlock(testKey(10), testKey(20), "10.0.0.2") + peerBlock(testKey(11), testKey(21), "10.0.1.7")
	want := []wgCall{
		{"addconf", interfaceBlock() + deviceBlocks},
		{"syncconf", interfaceBlock() + deviceBlocks + peerBlock(testKey(30), testKey(31), "10.5.1.2")},
	}
	if len(m.wgCalls) != 2 || m.wgCalls[0] != want[0] || m.wgCalls[1] != want[1] {
		t.Errorf("wg calls %q, want %q", m.wgCalls, want)
	}
	if m.files[jobPeersPath] != answer {
		t.Errorf("job-peers holds %q, want the query's answer", m.files[jobPeersPath])
	}
	names := `{"` + testKey(10) + `":"alice","` + testKey(11) + `":"bob","` + testKey(30) + `":"job-5-258"}` + "\n"
	if m.files[peerNamesPath] != names {
		t.Errorf("peer-names holds %q, want %q", m.files[peerNamesPath], names)
	}
	if len(m.logs) != 0 {
		t.Errorf("logged %v", m.logs)
	}
}

func TestSyncFailedQueryKeepsLastJobs(t *testing.T) {
	devices := devicesJSON(device("alice", testKey(10), "10.0.0.2"))
	preshared := `{"alice":"` + testKey(20) + `"}`
	prior := "[" + jobJSON("1", "1", testKey(30), testKey(31)) + "]"
	m, ok := runSync(t, syncSetup{devices: devices, presharedKeys: preshared, queryFails: true, priorJobs: prior})
	if !ok {
		t.Fatalf("Sync failed, logs %v", m.logs)
	}
	want := interfaceBlock() + peerBlock(testKey(10), testKey(20), "10.0.0.2") + peerBlock(testKey(30), testKey(31), "10.1.0.1")
	if len(m.wgCalls) != 2 || m.wgCalls[1].configuration != want {
		t.Errorf("syncconf got %q, want %q", m.wgCalls, want)
	}
	if m.files[jobPeersPath] != prior {
		t.Errorf("a failed query changed job-peers to %q", m.files[jobPeersPath])
	}
	if len(m.logs) != 1 || !strings.Contains(m.logs[0], "job query failed") {
		t.Errorf("logs %v", m.logs)
	}
}

func TestSyncFailedQueryBeforeFirstAnswerAppliesDevicesAlone(t *testing.T) {
	devices := devicesJSON(device("alice", testKey(10), "10.0.0.2"))
	m, ok := runSync(t, syncSetup{devices: devices, presharedKeys: `{"alice":"` + testKey(20) + `"}`, queryFails: true})
	if !ok {
		t.Fatalf("Sync failed, logs %v", m.logs)
	}
	want := interfaceBlock() + peerBlock(testKey(10), testKey(20), "10.0.0.2")
	if len(m.wgCalls) != 2 || m.wgCalls[1].configuration != want {
		t.Errorf("syncconf got %q", m.wgCalls)
	}
	if _, exists := m.files[jobPeersPath]; exists {
		t.Error("a failed first query wrote job-peers")
	}
}

func TestSyncEmptyAnswerRemovesJobs(t *testing.T) {
	prior := "[" + jobJSON("1", "1", testKey(30), testKey(31)) + "]"
	m, ok := runSync(t, syncSetup{devices: "{}", presharedKeys: "{}", jobAnswer: "[]\n", priorJobs: prior})
	if !ok {
		t.Fatalf("Sync failed, logs %v", m.logs)
	}
	if len(m.wgCalls) != 2 || m.wgCalls[1].configuration != interfaceBlock() {
		t.Errorf("syncconf got %q, want the interface alone", m.wgCalls)
	}
	if m.files[peerNamesPath] != "{}\n" {
		t.Errorf("peer-names holds %q", m.files[peerNamesPath])
	}
}

func TestSyncStopsBeforeWgOnBadInput(t *testing.T) {
	good := devicesJSON(device("alice", testKey(10), "10.0.0.2"))
	goodKeys := `{"alice":"` + testKey(20) + `"}`
	cases := []struct {
		name     string
		mutate   func(m *fakeMachine)
		wantLogs []string
	}{
		{"devices parameter missing", func(m *fakeMachine) { delete(m.parameters, "wireguard-devices") }, nil},
		{"devices are no object", func(m *fakeMachine) { m.parameters["wireguard-devices"] = `[]` }, []string{"parameter is not a JSON object of objects"}},
		{"a device is no object", func(m *fakeMachine) { m.parameters["wireguard-devices"] = `{"a":1}` }, []string{"parameter is not a JSON object of objects"}},
		{"devices are invalid JSON", func(m *fakeMachine) { m.parameters["wireguard-devices"] = `{"a":` }, []string{"parameter is not a JSON object of objects"}},
		{"preshared keys unreadable", func(m *fakeMachine) { m.unreadable[presharedKeysPath] = true }, nil},
		{"preshared keys are an array", func(m *fakeMachine) { m.files[presharedKeysPath] = `[]` }, []string{"preshared keys are not one JSON object"}},
		{"private key unreadable", func(m *fakeMachine) { m.unreadable[privateKeyPath] = true }, nil},
		{"private key short", func(m *fakeMachine) { m.files[privateKeyPath] = "abc=" }, []string{"private key of wg0 is malformed"}},
		{"private key with newline", func(m *fakeMachine) { m.files[privateKeyPath] = testKey(1) + "\n" }, []string{"private key of wg0 is malformed"}},
		{"port unset", func(m *fakeMachine) { delete(m.environment, "WIREGUARD_PORT") }, []string{"WIREGUARD_PORT is not set"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			m := wireguardMachine(t, syncSetup{devices: good, presharedKeys: goodKeys, jobAnswer: "[]"})
			c.mutate(m)
			if Sync() {
				t.Error("Sync succeeded")
			}
			if len(m.wgCalls) != 0 || m.psqlCalls != 0 {
				t.Errorf("wg calls %v, psql calls %d", m.wgCalls, m.psqlCalls)
			}
			if !slices.EqualFunc(m.logs, c.wantLogs, strings.Contains) {
				t.Errorf("logs %q, want lines that contain %q", m.logs, c.wantLogs)
			}
		})
	}
}

func TestSyncValidatesPortBeforeWg(t *testing.T) {
	for _, port := range []string{"1", "65535", "00008"} {
		t.Run(port, func(t *testing.T) {
			m := wireguardMachine(t, syncSetup{devices: "{}", presharedKeys: "{}", jobAnswer: "[]"})
			m.environment["WIREGUARD_PORT"] = port
			want := interfaceBlockAt(port)
			if !Sync() || len(m.wgCalls) != 2 || m.wgCalls[0] != (wgCall{"addconf", want}) || m.wgCalls[1] != (wgCall{"syncconf", want}) {
				t.Errorf("wg calls %q, logs %q", m.wgCalls, m.logs)
			}
		})
	}
	for _, port := range []string{"", "0", "65536", "-1", "+1", "0x1", "1_0", " 1", "1\n", "port"} {
		m := wireguardMachine(t, syncSetup{devices: "{}", presharedKeys: "{}", jobAnswer: "[]"})
		m.environment["WIREGUARD_PORT"] = port
		if Sync() || len(m.wgCalls) != 0 || m.psqlCalls != 0 || len(m.logs) != 1 || !strings.Contains(m.logs[0], "decimal port from 1 to 65535") {
			t.Errorf("port %q: wg calls %q, psql calls %d, logs %q", port, m.wgCalls, m.psqlCalls, m.logs)
		}
	}
}

func TestSyncWgFailures(t *testing.T) {
	devices := devicesJSON(device("alice", testKey(10), "10.0.0.2"))
	for _, failing := range []string{"addconf", "syncconf"} {
		m := wireguardMachine(t, syncSetup{devices: devices, presharedKeys: `{"alice":"` + testKey(20) + `"}`, jobAnswer: "[]"})
		m.wgFails[failing] = true
		if Sync() {
			t.Errorf("Sync succeeded while %s failed", failing)
		}
		if len(m.wgCalls) == 0 || m.wgCalls[len(m.wgCalls)-1].subcommand != failing {
			t.Errorf("Sync made the wg calls %q, and its last call should be %s", m.wgCalls, failing)
		}
		if failing == "addconf" && m.psqlCalls != 0 {
			t.Error("the job query ran after addconf failed")
		}
		if failing == "syncconf" && m.files[peerNamesPath] != "" {
			t.Error("peer-names was written after syncconf failed")
		}
	}
}

func TestSyncMalformedJobAnswersStopBeforeSyncconf(t *testing.T) {
	for _, answer := range []string{`{}`, `[1]`, `[`, `null`} {
		m, ok := runSync(t, syncSetup{devices: "{}", presharedKeys: "{}", jobAnswer: answer})
		if ok || len(m.wgCalls) != 1 {
			t.Errorf("answer %q: ok %v, wg calls %v", answer, ok, m.wgCalls)
		}
	}
}

func TestSyncSkipsNullJob(t *testing.T) {
	m, ok := runSync(t, syncSetup{devices: "{}", presharedKeys: "{}", jobAnswer: `[null]`})
	if !ok || len(m.wgCalls) != 2 || m.wgCalls[1] != (wgCall{"syncconf", interfaceBlock()}) || m.files[peerNamesPath] != "{}\n" {
		t.Errorf("Sync returned %v, wg calls %q, peer-names %q", ok, m.wgCalls, m.files[peerNamesPath])
	}
	if len(m.logs) != 1 || !strings.Contains(m.logs[0], "skipped the peer job-null-null:") {
		t.Errorf("logs %q, want a skip of job-null-null", m.logs)
	}
}

func TestSyncSkipsPeersThatWgCouldNotTake(t *testing.T) {
	good := testKey(10)
	devices := devicesJSON(
		device("goodone", good, "10.0.0.2"),
		device("nopsk", testKey(11), "10.0.0.3"),
		device("badpsk", testKey(12), "10.0.0.4"),
		device("badkey", "not-a-key", "10.0.0.5"),
		device("outside", testKey(13), "10.1.0.5"),
		device("zero", testKey(14), "10.0.0.05"),
		device("big", testKey(15), "10.0.0.256"),
		device("newline", testKey(16), "10.0.0.7\\n[Peer]"),
		device("v6", testKey(17), "::1"),
	)
	preshared := `{"goodone":"` + testKey(20) + `","badpsk":"x","badkey":"` + testKey(21) + `","outside":"` + testKey(22) + `","zero":"` + testKey(23) +
		`","big":"` + testKey(24) + `","newline":"` + testKey(25) + `","v6":"` + testKey(26) + `"}`
	m, ok := runSync(t, syncSetup{devices: devices, presharedKeys: preshared, jobAnswer: "[]"})
	if !ok {
		t.Fatalf("Sync failed, logs %v", m.logs)
	}
	want := interfaceBlock() + peerBlock(good, testKey(20), "10.0.0.2")
	if m.wgCalls[1].configuration != want {
		t.Errorf("syncconf got %q", m.wgCalls[1].configuration)
	}
	if len(m.logs) != 8 {
		t.Errorf("logged %d skips, want 8: %v", len(m.logs), m.logs)
	}
	for _, name := range []string{"nopsk", "badpsk", "badkey", "outside", "zero", "big", "newline", "v6"} {
		found := false
		for _, line := range m.logs {
			found = found || strings.Contains(line, "wireguard-sync skipped the peer "+name+":")
		}
		if !found {
			t.Errorf("no skip logged for %s", name)
		}
	}
}

func TestSyncRepeatedDeviceNameKeepsFirstPlaceAndLastValue(t *testing.T) {
	devices := `{"a":{"public_key":"` + testKey(10) + `","address":"10.0.0.2"},"b":{"public_key":"` + testKey(11) + `","address":"10.0.0.3"},"a":{"public_key":"` + testKey(12) + `","address":"10.0.0.4"}}`
	preshared := `{"a":"` + testKey(20) + `","b":"` + testKey(21) + `"}`
	m, ok := runSync(t, syncSetup{devices: devices, presharedKeys: preshared, jobAnswer: "[]"})
	if !ok {
		t.Fatalf("Sync failed, logs %v", m.logs)
	}
	want := interfaceBlock() + peerBlock(testKey(12), testKey(20), "10.0.0.4") + peerBlock(testKey(11), testKey(21), "10.0.0.3")
	if m.wgCalls[0].configuration != want {
		t.Errorf("addconf got %q, want %q", m.wgCalls[0].configuration, want)
	}
}

func TestSyncJobAddresses(t *testing.T) {
	cases := []struct {
		name    string
		block   string
		number  string
		address string
		jobName string
	}{
		{"smallest", "1", "1", "10.1.0.1", "job-1-1"},
		{"number 256", "1", "256", "10.1.1.0", "job-1-256"},
		{"largest", "255", "65535", "10.255.255.255", "job-255-65535"},
		{"block 0", "0", "1", "", "job-0-1"},
		{"block 256", "256", "1", "", "job-256-1"},
		{"number 0", "1", "0", "", "job-1-0"},
		{"number 65536", "1", "65536", "", "job-1-65536"},
		{"negative number", "1", "-1", "", "job-1-?"},
		{"fraction", "1", "1.5", "", "job-1-?"},
		{"spelled 5.0", "5", "50e-1", "10.5.0.5", "job-5-5"},
		{"exponent block", "5e0", "7", "10.5.0.7", "job-5-7"},
		{"string block", `"5"`, "7", "", `job-"5"-7`},
		{"null number", "5", "null", "", "job-5-null"},
		{"true block", "true", "7", "", "job-true-7"},
		{"array number", "5", "[1]", "", "job-5-?"},
		{"huge number", "5", "1e400", "", "job-5-?"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			answer := "[" + jobJSON(c.block, c.number, testKey(30), testKey(31)) + "]"
			m, ok := runSync(t, syncSetup{devices: "{}", presharedKeys: "{}", jobAnswer: answer})
			if !ok {
				t.Fatalf("Sync failed, logs %v", m.logs)
			}
			wantConfiguration := interfaceBlock()
			wantNames := "{}\n"
			if c.address != "" {
				wantConfiguration += peerBlock(testKey(30), testKey(31), c.address)
				wantNames = `{"` + testKey(30) + `":"` + strings.ReplaceAll(c.jobName, `"`, `\"`) + `"}` + "\n"
			} else if len(m.logs) != 1 || !strings.Contains(m.logs[0], "wireguard-sync skipped the peer "+c.jobName+":") {
				t.Errorf("logs %v, want a skip of %s", m.logs, c.jobName)
			}
			if m.wgCalls[1].configuration != wantConfiguration || m.files[peerNamesPath] != wantNames {
				t.Errorf("syncconf %q, peer-names %q", m.wgCalls[1].configuration, m.files[peerNamesPath])
			}
		})
	}
}

func TestSyncSkipsJobsThatShareAKey(t *testing.T) {
	devices := devicesJSON(device("alice", testKey(10), "10.0.0.2"))
	preshared := `{"alice":"` + testKey(20) + `"}`
	answer := "[" + strings.Join([]string{
		jobJSON("1", "1", testKey(10), testKey(31)), // The device holds this key.
		jobJSON("1", "2", testKey(40), testKey(32)), // This job shares its key with the next job.
		jobJSON("1", "3", testKey(40), testKey(33)),
		jobJSON("1", "4", testKey(41), testKey(34)), // This job's key is unique.
	}, ",") + "]"
	m, ok := runSync(t, syncSetup{devices: devices, presharedKeys: preshared, jobAnswer: answer})
	if !ok {
		t.Fatalf("Sync failed, logs %v", m.logs)
	}
	want := interfaceBlock() + peerBlock(testKey(10), testKey(20), "10.0.0.2") + peerBlock(testKey(41), testKey(34), "10.1.0.4")
	if m.wgCalls[1].configuration != want {
		t.Errorf("syncconf got %q", m.wgCalls[1].configuration)
	}
	if len(m.logs) != 3 {
		t.Errorf("logs %v, want three skips", m.logs)
	}
}

func TestSyncKeepsASharedKeyOnItsDevice(t *testing.T) {
	// Two devices with one key both reach wg, which keeps the last. The peer names keep the first place and the last name.
	devices := devicesJSON(device("a", testKey(10), "10.0.0.2"), device("b", testKey(10), "10.0.0.3"))
	preshared := `{"a":"` + testKey(20) + `","b":"` + testKey(21) + `"}`
	m, ok := runSync(t, syncSetup{devices: devices, presharedKeys: preshared, jobAnswer: "[]"})
	if !ok {
		t.Fatalf("Sync failed, logs %v", m.logs)
	}
	if m.files[peerNamesPath] != `{"`+testKey(10)+`":"b"}`+"\n" {
		t.Errorf("peer-names holds %q", m.files[peerNamesPath])
	}
}

func TestSyncPeerNamesQuoteSpecialNames(t *testing.T) {
	devices := `{"we\"ird\\name":{"public_key":"` + testKey(10) + `","address":"10.0.0.2"}}`
	preshared := `{"we\"ird\\name":"` + testKey(20) + `"}`
	m, ok := runSync(t, syncSetup{devices: devices, presharedKeys: preshared, jobAnswer: "[]"})
	if !ok {
		t.Fatalf("Sync failed, logs %v", m.logs)
	}
	if m.files[peerNamesPath] != `{"`+testKey(10)+`":"we\"ird\\name"}`+"\n" {
		t.Errorf("peer-names holds %q", m.files[peerNamesPath])
	}
}

func TestWireguardKeyAgreesWithBase64(t *testing.T) {
	random := rand.New(rand.NewSource(1))
	const alphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/="
	accepted := 0
	for n := 0; n < 200000; n++ {
		length := 44
		if n%10 == 0 {
			length = 40 + random.Intn(8)
		}
		var sb strings.Builder
		for i := 0; i < length; i++ {
			sb.WriteByte(alphabet[random.Intn(len(alphabet))])
		}
		candidate := sb.String()
		if n%2 == 0 && length == 44 {
			// Force the shape of a real key, so that the accepted cases are not rare.
			candidate = candidate[:43] + "="
		}
		decoded, err := base64.StdEncoding.Strict().DecodeString(candidate)
		want := err == nil && len(decoded) == 32
		if IsWireguardKey(candidate) != want {
			t.Fatalf("IsWireguardKey(%q) = %v, base64 says %v", candidate, !want, want)
		}
		if want {
			accepted++
		}
	}
	if accepted < 1000 {
		t.Errorf("only %d generated keys were valid, so the test checks too little", accepted)
	}
	for _, bad := range []string{"", testKey(1) + "\n", " " + testKey(1), testKey(1)[:43], testKey(1) + "=", "\x00" + testKey(1)[1:]} {
		if IsWireguardKey(bad) {
			t.Errorf("IsWireguardKey accepted %q", bad)
		}
	}
}

func TestDeviceAddressAgreesWithNetip(t *testing.T) {
	random := rand.New(rand.NewSource(2))
	pieces := []string{"0", "1", "9", "10", "99", "100", "199", "200", "249", "250", "255", "256", "300", "00", "01", "010", "-1", "", "a", "1000"}
	accepted := 0
	for n := 0; n < 200000; n++ {
		candidate := "10.0." + pieces[random.Intn(len(pieces))] + "." + pieces[random.Intn(len(pieces))]
		switch n % 20 {
		case 1:
			candidate = "10.1." + pieces[random.Intn(len(pieces))] + "." + pieces[random.Intn(len(pieces))]
		case 2:
			candidate += "\n"
		case 3:
			candidate += "."
		case 4:
			candidate = " " + candidate
		}
		address, err := netip.ParseAddr(candidate)
		want := err == nil && address.Is4() && address.String() == candidate && strings.HasPrefix(candidate, "10.0.")
		if deviceAddress.MatchString(candidate) != want {
			t.Fatalf("deviceAddress(%q) = %v, netip says %v", candidate, !want, want)
		}
		if want {
			accepted++
		}
	}
	if accepted < 1000 {
		t.Errorf("only %d generated addresses were valid", accepted)
	}
}
