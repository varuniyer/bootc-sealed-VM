package commands

import (
	"encoding/json/v2"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"
)

// fakeBoot records what a step or service of the boot does beyond what fakeMachine records.
type fakeBoot struct {
	*fakeMachine
	commands []string
	// failing holds how many more times a command line that starts with each key fails.
	failing map[string]int
	outputs map[string]string
	secrets map[string]int
	owners  map[string]int
	links   map[string]string
	clock   time.Time
	synced  []string
}

func installFakeBoot(t *testing.T) *fakeBoot {
	t.Helper()
	m := &fakeBoot{fakeMachine: installFakeMachine(t), failing: map[string]int{}, outputs: map[string]string{}, secrets: map[string]int{}, owners: map[string]int{}, links: map[string]string{}}
	savedNow, savedPause, savedRun, savedOutput := now, pause, runCommand, commandOutput
	savedExists, savedHolds, savedMake, savedInstall := fileExists, fileHoldsBytes, createDirectoryTree, installSecretFile
	savedOwner, savedSymlink, savedSync, savedSend := changeOwner, symlink, syncDirectory, httpSend
	t.Cleanup(func() {
		now, pause, runCommand, commandOutput = savedNow, savedPause, savedRun, savedOutput
		fileExists, fileHoldsBytes, createDirectoryTree, installSecretFile = savedExists, savedHolds, savedMake, savedInstall
		changeOwner, symlink, syncDirectory, httpSend = savedOwner, savedSymlink, savedSync, savedSend
	})
	now = func() time.Time { return m.clock }
	pause = func(d time.Duration) { m.clock = m.clock.Add(d) }
	run := func(commandLine []string) bool {
		line := strings.Join(commandLine, " ")
		m.commands = append(m.commands, line)
		for prefix, left := range m.failing {
			if strings.HasPrefix(line, prefix) && left > 0 {
				m.failing[prefix]--
				return false
			}
		}
		return true
	}
	runCommand = run
	commandOutput = func(commandLine []string) (string, bool) {
		ok := run(commandLine)
		return m.outputs[strings.Join(commandLine[2:], " ")], ok
	}
	fileExists = func(path string) bool { _, ok := m.files[path]; return ok }
	fileHoldsBytes = func(path string) bool { return m.files[path] != "" }
	createDirectoryTree = func(string) bool { return true }
	installSecretFile = func(path string, contents string, owner int) bool {
		m.files[path], m.secrets[path] = contents, owner
		return true
	}
	changeOwner = func(path string, owner int) bool { m.owners[path] = owner; return true }
	symlink = func(target string, path string) bool { m.links[path] = target; return true }
	syncDirectory = func(path string) bool { m.synced = append(m.synced, path); return true }
	return m
}

// parameters answers the Parameter Store calls of awsAPI with values.
func (m *fakeBoot) parameters(values map[string]string) {
	var names []string
	for name, value := range values {
		names = append(names, `{"Name":"/bootc-vm/`+name+`"}`)
		answer, err := json.Marshal(map[string]any{"Parameter": map[string]string{"Value": value}})
		if err != nil {
			panic(err)
		}
		m.awsAnswers[`ssm AmazonSSM.GetParameter {"Name":"/bootc-vm/`+name+`","WithDecryption":true}`] = string(answer)
	}
	m.awsAnswers[`ssm AmazonSSM.GetParametersByPath {"Path":"/bootc-vm/"}`] = `{"Parameters":[` + strings.Join(names, ",") + `]}`
}

var secretOwners = map[string]int{"/run/david/password-hash": 2003, "/run/solomail/password-hash": 2002, "/run/solomail/relay-password": 2002,
	"/run/solomail/dkim-key.pem": 2002, "/run/solomail/desec-token": 2002, "/run/gologdb/admin-password-hash": 2004}

const pendingSecrets = `{"david-password-hash":"D","mail-password-hash":"M","relay-password":"R","dkim-key":"K\n","desec-token":"T","gologdb-admin-password-hash":"G","boot-request":"abc"}`

func TestBootConfiguration(t *testing.T) {
	m := installFakeBoot(t)
	m.parameters(map[string]string{"pending-secrets": pendingSecrets})
	if !BootConfiguration("/store") {
		t.Fatalf("logs %v", m.logs)
	}
	for path, owner := range secretOwners {
		if got, ok := m.secrets[path]; !ok || got != owner {
			t.Errorf("%s belongs to %d, %v", path, got, ok)
		}
	}
	if len(m.secrets) != len(secretOwners) || m.files["/run/solomail/dkim-key.pem"] != "K\n" || m.stdout != "stored boot request abc\n" || !slices.Equal(m.synced, []string{"/store"}) {
		t.Errorf("secrets %v, stdout %q, synced %v", m.secrets, m.stdout, m.synced)
	}
}

func TestBootConfigurationOfALaterBoot(t *testing.T) {
	m := installFakeBoot(t)
	m.parameters(nil)
	for _, secret := range []string{"david-password-hash", "mail-password-hash", "relay-password", "dkim-key", "desec-token", "gologdb-admin-password-hash", "tailscale-auth-key"} {
		m.files["/store/"+secret] = secret
	}
	if !BootConfiguration("/store") {
		t.Fatalf("logs %v", m.logs)
	}
	if owner, ok := m.secrets["/run/boot-configuration/tailscale-auth-key"]; !ok || owner != 0 || len(m.synced) != 0 || m.stdout != "" {
		t.Errorf("secrets %v, synced %v, stdout %q", m.secrets, m.synced, m.stdout)
	}
}

func TestBootConfigurationStops(t *testing.T) {
	for pending, stored := range map[string]int{`{"../x":"y"}`: 0, `{"david-password-hash":"D"}`: 1} {
		m := installFakeBoot(t)
		m.parameters(map[string]string{"pending-secrets": pending})
		if BootConfiguration("/store") || len(m.secrets) != stored || len(m.logs) != 1 {
			t.Errorf("%s: secrets %v, logs %q", pending, m.secrets, m.logs)
		}
	}
}

func TestTailscaleUp(t *testing.T) {
	for _, c := range []struct {
		state, key string
		withKey    bool
	}{{"NeedsLogin", "k", true}, {"Running", "k", false}, {"NeedsLogin", "", false}} {
		m := installFakeBoot(t)
		m.files[tailscaleAuthKey] = c.key
		m.outputs["status --json --peers=false"] = `{"BackendState": "` + c.state + `", "MagicDNSSuffix": "tail1.ts.net"}`
		cli := "/usr/bin/tailscale --socket=/run/tailscale/tailscaled.sock "
		m.failing = map[string]int{cli + "status": 1, cli + "up": 1, cli + "cert": 2}
		if !TailscaleUp() {
			t.Fatalf("logs %v", m.logs)
		}
		up := cli + "up --accept-dns=false --netfilter-mode=off --hostname=bootc-vm --timeout=30s"
		if c.withKey {
			up += " --auth-key=file:" + tailscaleAuthKey
		}
		status := cli + "status --json --peers=false"
		cert := cli + "cert --cert-file=/run/gologdb/certificate.pem --key-file=/run/gologdb/key.pem gologdb.tail1.ts.net"
		want := []string{status, status, up, status, up,
			cli + "serve --service=svc:david --https=443 unix:/run/tailnet-backends/david",
			cli + "serve --service=svc:solomail --tls-terminated-tcp=465 unix:/run/tailnet-backends/submission",
			cli + "serve --service=svc:solomail --tls-terminated-tcp=993 unix:/run/tailnet-backends/imap",
			cli + "serve --service=svc:gologdb --tcp=7001 unix:/run/tailnet-backends/gologdb",
			status, cert, cert, cert}
		if !slices.Equal(m.commands, want) || m.owners["/run/gologdb/key.pem"] != 2004 || m.clock.Sub(time.Time{}) != 2*5*time.Second+2*time.Minute {
			t.Errorf("state %s: commands %q, owners %v, waited %v", c.state, m.commands, m.owners, m.clock.Sub(time.Time{}))
		}
	}
	m := installFakeBoot(t)
	m.outputs["status --json --peers=false"] = `{"BackendState":"Running"}`
	if TailscaleUp() {
		t.Error("a status without a MagicDNS suffix was accepted")
	}
	m = installFakeBoot(t)
	m.failing["/usr/bin/tailscale --socket=/run/tailscale/tailscaled.sock serve"] = 1
	if TailscaleUp() || len(m.owners) != 0 {
		t.Error("a failed serve was accepted")
	}
}

func TestWaitForDefaultRoute(t *testing.T) {
	header := "Iface\tDestination\tGateway\n"
	m := installFakeBoot(t)
	m.files["/proc/net/route"] = header + "eth0\t00001FAC\t00000000\n"
	pause = func(d time.Duration) {
		m.clock = m.clock.Add(d)
		m.files["/proc/net/route"] = header + "eth0\t00000000\t01001FAC\n"
	}
	if !WaitForDefaultRoute() {
		t.Errorf("logs %v", m.logs)
	}
	m = installFakeBoot(t)
	m.files["/proc/net/route"] = header
	if WaitForDefaultRoute() || m.clock.Sub(time.Time{}) != 90*time.Second {
		t.Errorf("waited %v without a default route", m.clock.Sub(time.Time{}))
	}
}

func TestLoadModules(t *testing.T) {
	m := installFakeBoot(t)
	m.files["/load/b.conf"] = "# comment\n\nvfat\n"
	m.files["/load/a.conf"] = "ena\nloop"
	m.files["/load/c.txt"] = "other\n"
	if !LoadModules("/load") || !slices.Equal(m.commands, []string{"modprobe -a ena loop vfat"}) {
		t.Errorf("commands %q, logs %v", m.commands, m.logs)
	}
	m = installFakeBoot(t)
	m.files["/load/a.conf"] = "# only a comment\n"
	if LoadModules("/load") || len(m.commands) != 0 {
		t.Errorf("no module: commands %q", m.commands)
	}
}

func TestLinkPhc(t *testing.T) {
	m := installFakeBoot(t)
	m.files["/sys/class/ptp/ptp0/clock_name"] = "kvm\n"
	// listDirectory of the fake lists files alone, so the test adds each clock's directory as a file.
	m.files["/sys/class/ptp/ptp0"] = ""
	pause = func(time.Duration) {
		m.files["/sys/class/ptp/ptp1"] = ""
		m.files["/sys/class/ptp/ptp1/clock_name"] = "ena-ptp-05\n"
	}
	if !LinkPhc() || m.links["/dev/ptp_ena"] != "ptp1" {
		t.Errorf("links %v, logs %v", m.links, m.logs)
	}
}

func TestExtendPcr(t *testing.T) {
	m := installFakeBoot(t)
	// The digest is sha256sum's of "sysinit".
	if !ExtendPcr("11", "sysinit") || !slices.Equal(m.commands, []string{"tpm2_pcrextend 11:sha256=730bb5a583ba880c277e656d2dc8aba1a314a11b14d25b05153d2bab82567a48"}) {
		t.Errorf("commands %q", m.commands)
	}
}

// The expected header is curl 8.21.0's, from --aws-sigv4 'aws:amz:us-east-2:ssm' for the same request.
func TestAuthorizationAgreesWithCurl(t *testing.T) {
	got := authorization("ASIAFAKE", "s3cr+/et", "us-east-2", "ssm", [][2]string{
		{"content-type", "application/x-amz-json-1.1"}, {"host", "ssm.us-east-2.amazonaws.com"}, {"x-amz-date", "20261223T122859Z"},
		{"x-amz-security-token", "tok=="}, {"x-amz-target", "AmazonSSM.GetParameter"}},
		`{"Name":"/bootc-vm/domain","WithDecryption":true}`)
	want := "AWS4-HMAC-SHA256 Credential=ASIAFAKE/20261223/us-east-2/ssm/aws4_request, SignedHeaders=content-type;host;x-amz-date;x-amz-security-token;x-amz-target, Signature=eadb283325c843bc9b6f4ea651fdfd2c5550843eb3bcad3ae28dba9a24f07d98"
	if got != want {
		t.Errorf("authorization = %q, want %q", got, want)
	}
}

func TestAwsAPI(t *testing.T) {
	// installFakeMachine, which installFakeBoot calls, replaces awsAPI, which this test calls.
	signedAPI := awsAPI
	m := installFakeBoot(t)
	awsAPI = signedAPI
	var requests []string
	status := 200
	httpSend = func(request *http.Request) (int, string, error) {
		body := ""
		if request.Body != nil {
			data, _ := io.ReadAll(request.Body)
			body = string(data)
		}
		requests = append(requests, request.Method+" "+request.URL.String())
		switch request.URL.Path {
		case "/latest/api/token":
			return 200, "imds-token", nil
		case "/latest/meta-data/placement/region":
			return 200, "us-east-2", nil
		case "/latest/meta-data/iam/security-credentials/":
			return 200, "bootc-vm\n", nil
		case "/latest/meta-data/iam/security-credentials/bootc-vm":
			return 200, `{"AccessKeyId":"A","SecretAccessKey":"S","Token":"T"}`, nil
		}
		if body != "{}" || request.Header.Get("x-amz-target") != "Target" || !strings.Contains(request.Header.Get("Authorization"), "/us-east-2/ecr/aws4_request,") {
			t.Errorf("request %v %q", request.Header, body)
		}
		return status, "answer", nil
	}
	if answer, ok := awsAPI("api.ecr", "Target", "{}"); !ok || answer != "answer" || requests[len(requests)-1] != "POST https://api.ecr.us-east-2.amazonaws.com/" {
		t.Errorf("answer %q, requests %v, logs %v", answer, requests, m.logs)
	}
	status = 400
	if _, ok := awsAPI("api.ecr", "Target", "{}"); ok || m.logs[len(m.logs)-1] != "Target answered HTTP status 400." {
		t.Errorf("a refused call: logs %q", m.logs)
	}
}
