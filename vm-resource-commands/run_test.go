package resources

import (
	"bytes"
	"encoding/json"
	"io"
	"maps"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"vm-resources/certificates"
	"vm-resources/machine"
)

func useRunAccount(t *testing.T, account *fakeAccount) {
	t.Helper()
	directory := t.TempDir()
	if err := os.Mkdir(filepath.Join(directory, "containers"), 0700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"settings.json", "containers/policy.json", "letsencrypt-roots.pem"} {
		content, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		if name == "settings.json" {
			var settings map[string]any
			if err := json.Unmarshal(content, &settings); err != nil {
				t.Fatal(err)
			}
			settings["DOMAIN"] = account.settings.Domain
			content, err = json.Marshal(settings)
			if err != nil {
				t.Fatal(err)
			}
		}
		if err := os.WriteFile(filepath.Join(directory, name), content, 0600); err != nil {
			t.Fatal(err)
		}
	}
	t.Chdir(directory)
	account.environment()
}

func TestRunCreatesEachCodeCommitRepositoryOnce(t *testing.T) {
	account := newFakeAccount(t)
	useRunAccount(t, account)
	if status := Run([]string{"create-codecommit-repositories"}); status != 0 {
		t.Fatalf("create-codecommit-repositories returned %d", status)
	}
	s := account.settings
	want := []string{s.Repository, s.WebsiteRepository, s.ConfinedRepository, s.DavidRepository, s.SolomailRepository, s.GologdbRepository}
	slices.Sort(want)
	if repositories := slices.Sorted(maps.Keys(account.repositories)); !slices.Equal(repositories, want) {
		t.Errorf("create-codecommit-repositories created %v", repositories)
	}
	if writes := account.writes(0); !slices.Equal(writes, slices.Repeat([]string{"CodeCommit.CreateRepository"}, len(want))) {
		t.Errorf("the command wrote %v", writes)
	}
	calls := len(account.aws.Calls)
	if status := Run([]string{"create-codecommit-repositories"}); status != 0 || len(account.writes(calls)) != 0 {
		t.Errorf("the rerun returned %d and wrote %v", status, account.writes(calls))
	}
}

func TestRunReservesTheAddressOnce(t *testing.T) {
	account := newFakeAccount(t)
	account.addresses = nil
	useRunAccount(t, account)
	var log bytes.Buffer
	machine.UseLog(&log)
	if status := Run([]string{"reserve-address"}); status != 0 || len(account.addresses) != 1 || log.String() != "reserve-address allocated 192.0.2.8 as bootc-ip.\n" {
		t.Fatalf("reserve-address returned %d, addresses %v, log %q", status, account.addresses, log.String())
	}
	calls := len(account.aws.Calls)
	if status := Run([]string{"reserve-address"}); status != 0 || len(account.writes(calls)) != 0 {
		t.Errorf("the rerun returned %d and wrote %v", status, account.writes(calls))
	}
}

func TestRunPrintsTheRegion(t *testing.T) {
	account := newFakeAccount(t)
	useRunAccount(t, account)
	stdout, err := os.CreateTemp(t.TempDir(), "stdout")
	if err != nil {
		t.Fatal(err)
	}
	original := os.Stdout
	os.Stdout = stdout
	t.Cleanup(func() { os.Stdout = original; stdout.Close() })
	status := Run([]string{"region"})
	printed, err := os.ReadFile(stdout.Name())
	if err != nil {
		t.Fatal(err)
	}
	if status != 0 || string(printed) != "us-east-2\n" || len(account.aws.Calls) != 0 {
		t.Errorf("region returned %d, printed %q, and called AWS %v", status, printed, account.aws.Calls)
	}
}

func TestRunRemovesOnlyTheNamedDevice(t *testing.T) {
	account := newFakeAccount(t)
	useRunAccount(t, account)
	pending := account.parameter("pending-secrets")
	if status := Run([]string{"remove-device", "phone"}); status != 0 {
		t.Fatalf("remove-device returned %d", status)
	}
	var devices map[string]any
	if err := json.Unmarshal([]byte(account.parameter("wireguard-devices")), &devices); err != nil {
		t.Fatal(err)
	}
	order, values := putValues(account, 0)
	if !slices.Equal(order, []string{"wireguard-devices"}) || len(devices) != 1 || devices["laptop"] == nil || account.parameter("pending-secrets") != pending {
		t.Errorf("remove-device wrote %v, pending secrets changed %t", values, account.parameter("pending-secrets") != pending)
	}
	calls := len(account.aws.Calls)
	if status := Run([]string{"remove-device", "phone"}); status != 0 || len(account.writes(calls)) != 0 {
		t.Errorf("the rerun returned %d and wrote %v", status, account.writes(calls))
	}
}

func TestRunRemovesBootSecretsOnlyAfterANewVMAcceptsConnections(t *testing.T) {
	account := newFakeAccount(t)
	useRunAccount(t, account)
	path := account.settings.VMParameterPath
	_, certificate, ok := certificates.CreateTunnelCA("bootc-sealed-vm", "vm.example.org")
	if !ok {
		t.Fatal("CreateTunnelCA failed")
	}
	account.parameters[path+"tunnel-name"] = fakeParameter{value: "vm.example.org"}
	account.parameters[path+"tunnel-ca-certificate"] = fakeParameter{value: certificate}
	account.parameters[path+"postgresql-experiments-password-hash"] = fakeParameter{value: "first boot verifier"}
	account.instances = []*fakeInstance{{id: "i-existing", name: "bootc-vm", state: "running"}}
	var log bytes.Buffer
	machine.UseLog(&log)
	if status := Run([]string{"remove-boot-secrets"}); status != 1 || !strings.Contains(log.String(), "saw no boot of it begin") || len(account.writes(0)) != 0 {
		t.Fatalf("remove-boot-secrets returned %d, log %q, writes %v", status, log.String(), account.writes(0))
	}
	account.instances = nil
	checks := 0
	machine.UsePostgreSQL(func(host, port, roots string) ([]byte, bool, bool, string) {
		checks++
		if host != "vm.example.org" || port != "5432" || roots != certificate || account.parameter("pending-secrets") == "" || account.parameter("postgresql-experiments-password-hash") == "" {
			t.Fatalf("PostgreSQL check used %s:%s or boot secrets were already removed", host, port)
		}
		return []byte{1}, true, checks == 2, ""
	})
	if status := Run([]string{"remove-boot-secrets"}); status != 0 || checks != 2 || !slices.Equal(account.writes(0), []string{"SSM.DeleteParameters"}) || account.parameter("pending-secrets") != "" || account.parameter("postgresql-experiments-password-hash") != "" {
		t.Errorf("remove-boot-secrets returned %d after %d checks, writes %v", status, checks, account.writes(0))
	}
	calls := len(account.aws.Calls)
	if status := Run([]string{"remove-boot-secrets"}); status != 0 || len(account.writes(calls)) != 0 || checks != 2 {
		t.Errorf("the rerun returned %d and wrote %v after %d checks", status, account.writes(calls), checks)
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (roundTrip roundTripFunc) RoundTrip(request *http.Request) (*http.Response, error) {
	return roundTrip(request)
}

func TestRunPublishesTLSAOnlyForAVerifiedKey(t *testing.T) {
	account := newFakeAccount(t)
	useRunAccount(t, account)
	account.parameters[account.settings.VMParameterPath+"domain"] = fakeParameter{value: "example.org"}
	account.parameters[account.settings.VMParameterPath+"tunnel-name"] = fakeParameter{value: "vm.example.org"}
	var log bytes.Buffer
	machine.UseLog(&log)
	record := "3 1 1 51db303e0678e7659258273006eeab6932592cae094688e8c5a9b22dd3c34ecb"
	keyFailure := "certificate verification failed"
	machine.UseSMTPServerKey(func(host, port, name, pem string) ([]byte, string) {
		if host != "vm.example.org" || port != "25" || name != "mail.example.org" || !machine.ParsesAsCertificates(pem) || len(account.desec.TokensNamed("publish-tlsa")) != 0 {
			t.Fatalf("TLS check used %s:%s for %s or opened a deSEC token before validating the key", host, port, name)
		}
		return []byte("certificate key"), keyFailure
	})
	t.Cleanup(func() { machine.UseSMTPServerKey(nil) })
	local, err := url.Parse(account.desec.URL)
	if err != nil {
		t.Fatal(err)
	}
	defaultClient := http.DefaultClient
	var requests []string
	http.DefaultClient = &http.Client{Transport: roundTripFunc(func(request *http.Request) (*http.Response, error) {
		path, isAPI := strings.CutPrefix(request.URL.Path, "/api/v1")
		if request.URL.Host != "desec.io" || !isAPI {
			t.Fatalf("publish-tlsa sent an unexpected HTTP request to %s", request.URL)
		}
		requests = append(requests, request.Method+" "+path)
		if request.Method == http.MethodPatch {
			body, err := io.ReadAll(request.Body)
			if err != nil {
				t.Fatal(err)
			}
			request.Body.Close()
			request.Body = io.NopCloser(bytes.NewReader(body))
			var records []struct {
				TTL int `json:"ttl"`
			}
			if err := json.Unmarshal(body, &records); err != nil || len(records) != 1 || records[0].TTL != 3600 {
				t.Fatalf("TLSA PATCH carried %s", body)
			}
		}
		request = request.Clone(request.Context())
		request.URL.Scheme, request.URL.Host, request.URL.Path = local.Scheme, local.Host, path
		return http.DefaultTransport.RoundTrip(request)
	})}
	t.Cleanup(func() { http.DefaultClient = defaultClient })
	account.desec.Records["_25._tcp.mail.example.org TLSA"] = []string{"3 1 1 existing"}
	if status := Run([]string{"publish-tlsa"}); status != 1 || len(requests) != 0 || !strings.Contains(log.String(), "TLSA record is unchanged") || !slices.Equal(account.desec.Records["_25._tcp.mail.example.org TLSA"], []string{"3 1 1 existing"}) {
		t.Fatalf("failed TLS check returned %d, requested %v, log %q", status, requests, log.String())
	}
	keyFailure = ""
	log.Reset()
	if status := Run([]string{"publish-tlsa"}); status != 0 || log.String() != "publish-tlsa set _25._tcp.mail.example.org to "+record+".\n" || !slices.Equal(account.desec.Records["_25._tcp.mail.example.org TLSA"], []string{record}) {
		t.Fatalf("publish-tlsa returned %d, log %q, TLSA %v", status, log.String(), account.desec.Records["_25._tcp.mail.example.org TLSA"])
	}
	zone, rrsets, patch := slices.Index(requests, "GET /domains/"), slices.Index(requests, "GET /domains/example.org/rrsets/"), slices.Index(requests, "PATCH /domains/example.org/rrsets/")
	if zone < 0 || rrsets <= zone || patch <= rrsets || account.desec.Reads != 2 || account.desec.Patches != 1 || len(account.desec.TokensNamed("publish-tlsa")) != 0 || !strings.HasPrefix(requests[len(requests)-1], "DELETE /auth/tokens/") {
		t.Fatalf("publish-tlsa transferred %v, made %d DNS reads and %d patches", requests, account.desec.Reads, account.desec.Patches)
	}
	log.Reset()
	if status := Run([]string{"publish-tlsa"}); status != 0 || log.String() != "_25._tcp.mail.example.org already holds "+record+".\n" || account.desec.Patches != 1 || len(account.desec.TokensNamed("publish-tlsa")) != 0 {
		t.Errorf("the rerun returned %d, log %q, patches %d", status, log.String(), account.desec.Patches)
	}
}
