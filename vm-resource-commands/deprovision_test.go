package resources

import (
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/service/s3"

	"vm-resources/internal/awsfake"
)

func TestDeprovisionNamesAnObjectThatABucketKeeps(t *testing.T) {
	account := provisioned(t)
	// The RPM bucket keeps its policy, which denies the deletion of each object, and S3 answers each
	// kept key in the Errors of a DeleteObjects answer that succeeds.
	account.aws.Handle = func(call awsfake.Call) (any, error) {
		if call.Operation == "DeleteBucketPolicy" {
			return &s3.DeleteBucketPolicyOutput{}, nil
		}
		return account.handle(call)
	}
	failure := account.environment().deprovision()
	if !strings.Contains(failure, "openssl-4.0.3-1.fc46/0123.tar") || !strings.Contains(failure, "AccessDenied") || account.stack == nil {
		t.Errorf("deprovision gave %q and left the stack %v, want a failure naming the kept object and its code before the stack's deletion", failure, account.stack)
	}
}
