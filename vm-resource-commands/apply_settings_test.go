package resources

import (
	"slices"
	"strings"
	"testing"

	"vm-resources/machine"
)

func TestApplySettingsWritesRecordsAfterTheReboot(t *testing.T) {
	account := provisioned(t)
	account.settings.MTASTSMode = "testing"
	before := account.desec.Records["_mta-sts.example.org TXT"]
	env := account.environment()
	var duringReboot []string
	machine.UsePostgreSQL(func(host, port, rootsPEM string) ([]byte, bool, bool, string) {
		if account.rebootState != 0 {
			duringReboot = account.desec.Records["_mta-sts.example.org TXT"]
		}
		return account.answerPostgreSQL(host, port, rootsPEM)
	})
	if failure := env.applySettings(); failure != "" {
		t.Fatal(failure)
	}
	if !slices.Equal(duringReboot, before) || slices.Equal(account.desec.Records["_mta-sts.example.org TXT"], before) {
		t.Errorf("_mta-sts held %v before, %v during the reboot, %v after", before, duringReboot, account.desec.Records["_mta-sts.example.org TXT"])
	}
}

func TestApplySettingsRefusesAChangedBootVolumeSize(t *testing.T) {
	account := provisioned(t)
	account.settings.VMBootVolumeSize++
	calls, prompts, patches := len(account.aws.Calls), len(account.prompts), account.desec.Patches
	failure := account.environment().applySettings()
	if !strings.Contains(failure, "VM_BOOT_VOLUME_SIZE") || !strings.Contains(failure, "only a new VM") {
		t.Errorf("apply-settings returned %q", failure)
	}
	if writes := account.writes(calls); len(writes) != 0 || len(account.prompts) != prompts || account.desec.Patches != patches {
		t.Errorf("apply-settings wrote %v or changed prompts or DNS", writes)
	}
}

func TestApplySettingsChecksAllVMKeysBeforeWritingAnyPolicy(t *testing.T) {
	account := provisioned(t)
	delete(account.aliases, account.settings.ImageKey)
	key := account.keys[account.aliases[account.settings.SecurebootKey]]
	key.policy = `{"Statement":[]}`
	calls, prompts, patches := len(account.aws.Calls), len(account.prompts), account.desec.Patches
	failure := account.environment().applySettings()
	if !strings.Contains(failure, account.settings.ImageKey) || !strings.Contains(failure, "takes a reprovision") {
		t.Errorf("apply-settings returned %q", failure)
	}
	if writes := account.writes(calls); len(writes) != 0 || key.policy != `{"Statement":[]}` || len(account.prompts) != prompts || account.desec.Patches != patches {
		t.Errorf("apply-settings wrote %v or changed the policy, prompts, or DNS", writes)
	}
}
