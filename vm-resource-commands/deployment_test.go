package resources

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ssm"
	"golang.org/x/crypto/bcrypt"

	"vm-resources/machine"
)

// putValues returns the values of each PutParameter call since index, by key below the VM's path,
// in call order.
func putValues(account *fakeAccount, index int) ([]string, map[string]string) {
	var order []string
	values := map[string]string{}
	for _, call := range account.aws.Calls[index:] {
		if request, isPut := call.Request.(*ssm.PutParameterInput); isPut {
			if key, inVMPath := strings.CutPrefix(aws.ToString(request.Name), account.settings.VMParameterPath); inVMPath {
				order = append(order, key)
				values[key] = aws.ToString(request.Value)
			}
		}
	}
	return order, values
}

func decodePEM(t *testing.T, value string) []byte {
	t.Helper()
	block, _ := pem.Decode([]byte(value))
	if block == nil {
		t.Fatalf("no PEM block in %q", value)
	}
	return block.Bytes
}

func provisioned(t *testing.T) *fakeAccount {
	t.Helper()
	account := newFakeAccount(t)
	if failure := account.environment().provision(); failure != "" {
		t.Fatal(failure)
	}
	return account
}

func TestChangeRelayPassword(t *testing.T) {
	account := provisioned(t)
	account.answers["Relay password of the Forward Email alias mailbox@example.org"] = "the second relay password"
	calls := len(account.aws.Calls)
	if failure := account.environment().changeRelayPassword(); failure != "" {
		t.Fatal(failure)
	}
	order, values := putValues(account, calls)
	digest := sha256.Sum256([]byte(account.answers["Relay password of the Forward Email alias mailbox@example.org"]))
	if !slices.Equal(order, []string{"pending-secrets", "relay-password-sha256"}) || values["relay-password-sha256"] != hex.EncodeToString(digest[:]) || !strings.Contains(values["pending-secrets"], "the second relay password") {
		t.Errorf("writes %v of %v", order, values)
	}
	if writes := account.writes(calls); !slices.Contains(writes, "EC2.RebootInstances") || account.parameter("pending-secrets") != "" || account.storedSecrets["relay-password"] != "the second relay password" {
		t.Errorf("writes %v, pending secrets left %q, the VM stored %q", writes, account.parameter("pending-secrets"), account.storedSecrets["relay-password"])
	}
	calls = len(account.aws.Calls)
	if failure := account.environment().changeRelayPassword(); failure != "" {
		t.Fatal(failure)
	}
	if writes := account.writes(calls); len(writes) != 0 {
		t.Errorf("the rerun wrote %v", writes)
	}
}

// A writer of tunnel-name must not choose the host that a command connects to.
func TestCommandsRefuseAnotherTunnelName(t *testing.T) {
	account := provisioned(t)
	account.parameters[account.settings.VMParameterPath+"tunnel-name"] = fakeParameter{value: "vm.example.com"}
	account.settings.MTASTSMode = "testing"
	calls, prompts, patches := len(account.aws.Calls), len(account.prompts), account.desec.Patches
	env := account.environment()
	machine.UseMail(func(tunnelName, _, _ string) bool {
		t.Errorf("change-mail-password sent the password to %s", tunnelName)
		return false
	})
	for name, command := range map[string]func() string{
		"change-mail-password":  env.changeMailPassword,
		"change-relay-password": env.changeRelayPassword,
		"apply-settings":        env.applySettings,
		"deprovision":           env.deprovision,
		"a reboot": func() string {
			for _, instance := range account.instances {
				if instance.name == vmName && instance.state != "terminated" {
					return env.rebootVM(instance.id)
				}
			}
			return "no VM runs"
		},
		"add-device": func() string { return env.addDevice("tablet", "dGFibGV0", "tablet psk", false) },
	} {
		if failure := command(); !strings.Contains(failure, `holds "vm.example.com"`) || !strings.Contains(failure, `"vm.example.org"`) {
			t.Errorf("%s gave %q, want a failure naming both tunnel names", name, failure)
		}
	}
	// remove-boot-secrets checks the tunnel name only when secrets remain and no VM exists.
	account.instances = nil
	account.parameters[account.settings.VMParameterPath+"pending-secrets"] = fakeParameter{value: `{"mail-password-hash":"pending"}`}
	useRunAccount(t, account)
	var log bytes.Buffer
	machine.UseLog(&log)
	machine.UseSMTPServerKey(func(host, _, _, _ string) ([]byte, string) {
		t.Fatalf("publish-tlsa connected to %s", host)
		return nil, ""
	})
	t.Cleanup(func() { machine.UseSMTPServerKey(nil) })
	machine.UsePostgreSQL(func(host, _, _ string) ([]byte, bool, bool, string) {
		t.Fatalf("remove-boot-secrets connected to %s", host)
		return nil, false, false, ""
	})
	for _, name := range []string{"publish-tlsa", "remove-boot-secrets"} {
		log.Reset()
		if status := Run([]string{name}); status != 1 || !strings.Contains(log.String(), `holds "vm.example.com"`) || !strings.Contains(log.String(), `"vm.example.org"`) {
			t.Errorf("%s returned %d, log %q", name, status, log.String())
		}
	}
	if writes := account.writes(calls); len(writes) != 0 || len(account.prompts) != prompts || account.desec.Patches != patches {
		t.Errorf("the refused commands wrote %v and asked %v", writes, account.prompts[prompts:])
	}
}

func TestChangeMailPasswordReplacesStalePending(t *testing.T) {
	account := provisioned(t)
	stale, err := bcrypt.GenerateFromPassword([]byte("stopped run's password"), 4)
	if err != nil {
		t.Fatal(err)
	}
	account.parameters[account.settings.VMParameterPath+"pending-secrets"] = fakeParameter{value: fmt.Sprintf(`{"mail-password-hash":%q}`, stale)}
	account.mailAccepted = true
	if failure := account.environment().changeMailPassword(); failure != "" {
		t.Fatal(failure)
	}
	if bcrypt.CompareHashAndPassword([]byte(account.storedSecrets["mail-password-hash"]), []byte("mail password")) != nil || account.parameter("pending-secrets") != "" {
		t.Errorf("the VM stored %q, pending %q", account.storedSecrets["mail-password-hash"], account.parameter("pending-secrets"))
	}
}

func TestChangeMailPassword(t *testing.T) {
	account := provisioned(t)
	account.mailAccepted = true
	calls := len(account.aws.Calls)
	if failure := account.environment().changeMailPassword(); failure != "" {
		t.Fatal(failure)
	}
	if writes := account.writes(calls); len(writes) != 0 {
		t.Errorf("a password Stalwart accepts led to %v", writes)
	}
	account.mailAccepted = false
	if failure := account.environment().changeMailPassword(); failure != "" {
		t.Fatal(failure)
	}
	_, values := putValues(account, calls)
	var secrets map[string]string
	json.Unmarshal([]byte(values["pending-secrets"]), &secrets)
	if bcrypt.CompareHashAndPassword([]byte(secrets["mail-password-hash"]), []byte("mail password")) != nil || !slices.Contains(account.writes(calls), "EC2.RebootInstances") {
		t.Errorf("writes %v", account.writes(calls))
	}
}
