package resources

import (
	"slices"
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
