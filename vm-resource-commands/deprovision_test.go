package resources

import (
	"commands"
	kmstypes "github.com/aws/aws-sdk-go-v2/service/kms/types"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	s3types "github.com/aws/aws-sdk-go-v2/service/s3/types"

	"vm-resources/internal/awsfake"
)

func TestDeprovisionNamesAnObjectThatABucketKeeps(t *testing.T) {
	account := provisioned(t)
	account.aws.Handle = func(call awsfake.Call) (any, error) {
		if request, ok := call.Request.(*s3.DeleteObjectsInput); ok && aws.ToString(request.Bucket) == "sealed-go-linux-build-rpms-"+fakeAccountID {
			if account.rpmBucketPolicy || len(request.Delete.Objects) != 1 || aws.ToString(request.Delete.Objects[0].Key) != "openssl-4.0.3-1.fc46/0123.tar" {
				t.Fatalf("DeleteObjects took %+v with policy present %t", request.Delete.Objects, account.rpmBucketPolicy)
			}
			return &s3.DeleteObjectsOutput{Errors: []s3types.Error{{Key: request.Delete.Objects[0].Key, Code: aws.String("AccessDenied")}}}, nil
		}
		return account.handle(call)
	}
	failure := account.environment().deprovision()
	if !strings.Contains(failure, "openssl-4.0.3-1.fc46/0123.tar") || !strings.Contains(failure, "AccessDenied") || account.stack == nil {
		t.Errorf("deprovision gave %q and left the stack %v, want a failure naming the kept object and its code before the stack's deletion", failure, account.stack)
	}
}

func TestDeprovisionDeletesTheSESSMTPUserWithItsKeysAndPolicy(t *testing.T) {
	account := provisioned(t)
	if !account.smtpUserExists || len(account.smtpKeyIDs) != 1 || account.smtpPolicy == "" {
		t.Fatalf("provision left the IAM user %t with keys %v and policy %q", account.smtpUserExists, account.smtpKeyIDs, account.smtpPolicy)
	}
	if failure := account.environment().deprovision(); failure != "" {
		t.Fatal(failure)
	}
	if account.smtpUserExists || len(account.smtpKeyIDs) != 0 || account.smtpPolicy != "" {
		t.Errorf("deprovision left the IAM user %t with keys %v and policy %q", account.smtpUserExists, account.smtpKeyIDs, account.smtpPolicy)
	}
}

func TestDeprovisionSchedulesTheBuilderKeysDeletion(t *testing.T) {
	account := provisioned(t)
	key, err := account.keyFor(account.settings.BuilderKey)
	if err != nil {
		t.Fatal(err)
	}
	if failure := account.environment().deprovision(); failure != "" {
		t.Fatal(failure)
	}
	if _, aliased := account.aliases[account.settings.BuilderKey]; aliased || key.state != kmstypes.KeyStatePendingDeletion {
		t.Errorf("deprovision left the builder key aliased %t in state %s", aliased, key.state)
	}
}

func TestDeprovisionDeregistersTheCandidateAMI(t *testing.T) {
	account := provisioned(t)
	account.vmAMI.Name = aws.String(account.settings.VMAMIName + commands.CandidateAMISuffix)
	if failure := account.environment().deprovision(); failure != "" {
		t.Fatal(failure)
	}
	if account.vmAMI != nil {
		t.Error("deprovision kept the candidate AMI")
	}
}

func TestDeprovisionDeletesTheDowngradeTestSnapshotsAndDetachedVolumes(t *testing.T) {
	account := provisioned(t)
	account.snapshotIDs, account.volumeIDs = []string{"snap-1", "snap-2"}, []string{"vol-1"}
	if failure := account.environment().deprovision(); failure != "" {
		t.Fatal(failure)
	}
	if len(account.snapshotIDs) != 0 || len(account.volumeIDs) != 0 {
		t.Errorf("deprovision kept the snapshots %v and the volumes %v", account.snapshotIDs, account.volumeIDs)
	}
}
