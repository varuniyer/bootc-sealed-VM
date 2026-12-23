package commands

import (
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
	links    map[string]string
	clock    time.Time
}

func installFakeBoot(t *testing.T) *fakeBoot {
	t.Helper()
	m := &fakeBoot{fakeMachine: installFakeMachine(t), links: map[string]string{}}
	savedNow, savedPause, savedRun, savedSymlink, savedSend := now, pause, runCommand, symlink, httpSend
	t.Cleanup(func() {
		now, pause, runCommand, symlink, httpSend = savedNow, savedPause, savedRun, savedSymlink, savedSend
	})
	now = func() time.Time { return m.clock }
	pause = func(d time.Duration) { m.clock = m.clock.Add(d) }
	runCommand = func(commandLine []string) bool {
		m.commands = append(m.commands, strings.Join(commandLine, " "))
		return true
	}
	symlink = func(target string, path string) bool { m.links[path] = target; return true }
	return m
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
	// installFakeBoot replaces awsAPI, which this test calls.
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
