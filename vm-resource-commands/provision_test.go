package resources

import (
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"maps"
	"slices"
	"strings"
	"testing"
	"vm-resources/certificates"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	ec2types "github.com/aws/aws-sdk-go-v2/service/ec2/types"
	kmstypes "github.com/aws/aws-sdk-go-v2/service/kms/types"
	"github.com/aws/aws-sdk-go-v2/service/sfn"
	sfntypes "github.com/aws/aws-sdk-go-v2/service/sfn/types"

	"vm-resources/internal/awsfake"
	"vm-resources/kms"
	"vm-resources/parameters"
)

func TestProvisionCreatesTheDeployment(t *testing.T) {
	account := provisioned(t)
	// deSEC answers at most 10 reads a second from one account and refuses the next with 429.
	if account.desec.Reads >= 10 {
		t.Errorf("provision sent deSEC %d reads", account.desec.Reads)
	}
	order, values := putValues(account, 0)
	var secrets map[string]string
	if err := json.Unmarshal([]byte(values["pending-secrets"]), &secrets); err != nil {
		t.Fatal(err)
	}
	if want := []string{"boot-request", "david-password-hash", "desec-token", "dkim-key", "gologdb-admin-password-hash", "mail-password-hash", "relay-password", "tailscale-auth-key"}; !slices.Equal(slices.Sorted(maps.Keys(secrets)), want) {
		t.Errorf("pending secrets %v, want %v", slices.Sorted(maps.Keys(secrets)), want)
	}
	if pendingIndex := slices.Index(order, "pending-secrets"); pendingIndex != 0 {
		t.Errorf("pending-secrets is written at %d, after another parameter", pendingIndex)
	}
	for key, password := range map[string]string{"mail-password-hash": "mail password", "david-password-hash": "mail password", "gologdb-admin-password-hash": "gologdb password"} {
		if !hashMatches(t, secrets, key, password) {
			t.Errorf("%s does not match its password", key)
		}
	}
	if !strings.HasPrefix(secrets["mail-password-hash"], "$pbkdf2-sha256$i=600000$") || !strings.HasPrefix(secrets["david-password-hash"], "pbkdf2-sha256$600000$") ||
		!strings.HasPrefix(secrets["gologdb-admin-password-hash"], "pbkdf2-sha256$600000$") || secrets["tailscale-auth-key"] != "tskey-auth-fake" {
		t.Errorf("the hashes' forms or the auth key differ: %v", secrets)
	}
	if secrets["relay-password"] != certificates.SESSMTPPassword("secret-of-AKIAFAKEKEY000000001", "us-east-2") || values["relay-username"] != "AKIAFAKEKEY000000001" ||
		values["relay-host"] != "email-smtp.us-east-2.amazonaws.com" || !slices.Equal(account.smtpKeyIDs, []string{"AKIAFAKEKEY000000001"}) {
		t.Errorf("the relay login differs: username %q, host %q, keys %v", values["relay-username"], values["relay-host"], account.smtpKeyIDs)
	}
	dkimKey, err := x509.ParsePKCS8PrivateKey(decodePEM(t, secrets["dkim-key"]))
	if err != nil {
		t.Fatal(err)
	}
	dkimPublic, _ := x509.MarshalPKIXPublicKey(dkimKey.(*rsa.PrivateKey).Public())
	if values["dkim-public-key"] != base64.StdEncoding.EncodeToString(dkimPublic) {
		t.Error("the DKIM public key is not the pending key's")
	}
	if want := []string{"acme-email", "desec-token-id", "dkim-public-key", "dkim-selector", "domain", "mail-alias-domains", "mail-user", "mta-sts-max-age", "mta-sts-mode", "pending-secrets", "relay-host", "relay-username", "website-alias-domains"}; !slices.Equal(slices.Sorted(maps.Keys(values)), want) {
		t.Errorf("provision wrote VM parameters %v, want %v", slices.Sorted(maps.Keys(values)), want)
	}
	for key, want := range map[string]string{
		"acme-email": "acme@example.org", "domain": "example.org", "mail-user": "mailbox", "dkim-selector": "mail",
		"website-alias-domains": "example.net, www.example.org", "mail-alias-domains": "example.net",
		"mta-sts-mode": "enforce", "mta-sts-max-age": "604800",
	} {
		if values[key] != want {
			t.Errorf("%s is %q, want %q", key, values[key], want)
		}
	}
	// provision deletes the boot secrets once the console shows that the first boot stored them.
	if account.parameter("pending-secrets") != "" || !maps.Equal(account.storedSecrets, secrets) {
		t.Error("the boot secrets remain, or the VM stored others")
	}
	writes := account.writes(0)
	if start, run := slices.Index(writes, "SFN.StartExecution"), slices.Index(writes, "EC2.RunInstances"); start < 0 || run < start || slices.Index(writes, "SSM.DeleteParameters") < run {
		t.Errorf("writes in the wrong order: %v", writes)
	}

	var launch *ec2.RunInstancesInput
	for _, call := range account.aws.Calls {
		if request, isRun := call.Request.(*ec2.RunInstancesInput); isRun {
			launch = request
			break
		}
	}
	if launch == nil {
		t.Fatal("no call took a *ec2.RunInstancesInput")
	}
	if aws.ToString(launch.ImageId) != aws.ToString(account.vmAMI.ImageId) || launch.InstanceType != ec2types.InstanceType(account.settings.VMInstanceType) ||
		aws.ToString(launch.NetworkInterfaces[0].NetworkInterfaceId) != "eni-1" || aws.ToString(launch.Placement.GroupName) != "sealed-go-linux-vm" ||
		aws.ToString(launch.IamInstanceProfile.Name) != "sealed-go-linux-vm" || aws.ToInt32(launch.BlockDeviceMappings[0].Ebs.VolumeSize) != int32(account.settings.VMBootVolumeSize) ||
		launch.BlockDeviceMappings[0].Ebs.VolumeType != ec2types.VolumeTypeGp3 || launch.MetadataOptions.HttpTokens != ec2types.HttpTokensStateRequired ||
		aws.ToInt32(launch.MetadataOptions.HttpPutResponseHopLimit) != 1 {
		t.Errorf("RunInstances took %+v", launch)
	}
	for _, key := range kms.SigningKeys(account.settings) {
		stored, err := account.keyFor(key.Alias)
		if err != nil || string(stored.spec) != key.Spec || stored.policy != kms.Policy(fakeAccountID) {
			t.Errorf("the key %s: %+v, %v", key.Alias, stored, err)
		}
	}
	builderKey, err := account.keyFor(account.settings.BuilderKey)
	if err != nil || builderKey.policy != `{"Statement":[{"Action":"kms:*","Effect":"Allow","Principal":{"AWS":"arn:aws:iam::123456789012:root"},"Resource":"*"},`+
		`{"Action":"kms:Sign","Condition":{"ArnNotEquals":{"aws:PrincipalArn":"arn:aws:iam::123456789012:role/sealed-go-linux-publisher"}},"Effect":"Deny","Principal":{"AWS":"*"},"Resource":"*"}],"Version":"2012-10-17"}` {
		t.Errorf("the builder key: %+v, %v", builderKey, err)
	}
	for key, want := range map[string]string{
		"Subnet": "subnet-a", "AddressAllocationId": "eipalloc-1", "BuildInstanceType": account.settings.BuildInstanceType, "TestInstanceType": account.settings.TestInstanceType,
		"PublisherInstanceType": account.settings.PublisherInstanceType,
		"RpmCacheKey":           "alias/sealed-go-linux-rpm-cache", "VmAmiName": account.settings.VMAMIName,
	} {
		if account.stack.parameters[key] != want {
			t.Errorf("the stack's %s is %q, want %q", key, account.stack.parameters[key], want)
		}
	}
	build := account.parameters[account.settings.BuildParameterPath+parameters.BuildInstanceAMIID]
	if build.value != "ami-fedora-1" || build.dataType != "aws:ec2:image" || account.parameters[account.settings.BuildParameterPath+parameters.SecurebootCertificate].value == "" {
		t.Errorf("the build parameters: %+v", account.parameters)
	}

	records := account.desec.Records
	for key, want := range map[string][]string{
		"mail.example.org A": {"192.0.2.7"}, "vm.example.org A": nil, ".example.net MX": {"10 mail.example.org."},
		".example.org TXT": {`"google-site-verification=x"`, `"v=spf1 include:amazonses.com -all"`}, "www.example.org MX": {"0 ."},
		"mta-sts.example.net A": {"192.0.2.7"}, "mta-sts.example.net CAA": records["mta-sts.example.org CAA"], "_mta-sts.example.net TXT": records["_mta-sts.example.org TXT"],
	} {
		if !slices.Equal(records[key], want) {
			t.Errorf("%s holds %v, want %v", key, records[key], want)
		}
	}
	// The text is solomail's policy (mtasts.go), whose id is the first 32 digits of its SHA-256.
	policyDigest := sha256.Sum256([]byte("version: STSv1\r\nmode: enforce\r\nmx: mail.example.org\r\nmax_age: 604800\r\n"))
	if want := []string{`"v=STSv1; id=` + hex.EncodeToString(policyDigest[:16]) + `"`}; !slices.Equal(records["_mta-sts.example.org TXT"], want) || !slices.Equal(records["mta-sts.example.org CAA"], records[".example.org CAA"]) || len(records[".example.org CAA"]) != 1 {
		t.Errorf("_mta-sts.example.org holds %v, want %v, and mta-sts.example.org's CAA set is %v", records["_mta-sts.example.org TXT"], want, records["mta-sts.example.org CAA"])
	}
	if len(account.desec.TokensNamed("provision")) != 0 {
		t.Error("the run's deSEC token remains")
	}
	solomail := account.desec.TokensNamed("solomail")
	if len(solomail) != 1 || solomail[0].Secret != secrets["desec-token"] || solomail[0].ID != values["desec-token-id"] || !slices.Equal(solomail[0].AllowedSubnets, []string{"192.0.2.7/32"}) {
		t.Errorf("the VM's deSEC token: %+v", solomail)
	}
}

func TestProvisionChecksTheExecutionItStartedBeforeEC2ShowsTheBuild(t *testing.T) {
	for _, tc := range []struct {
		name         string
		status       sfntypes.ExecutionStatus
		earlierBuild bool
	}{
		{"failed", sfntypes.ExecutionStatusFailed, false},
		{"timed out", sfntypes.ExecutionStatusTimedOut, false},
		{"aborted", sfntypes.ExecutionStatusAborted, false},
		{"succeeded before EC2 visibility", sfntypes.ExecutionStatusSucceeded, false},
		{"succeeded after an earlier build", sfntypes.ExecutionStatusSucceeded, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			account := newFakeAccount(t)
			if tc.earlierBuild {
				account.instances = []*fakeInstance{{id: "i-earlier-build", name: account.settings.BuildInstanceName, state: "running"}}
			}
			started, descriptions, ec2Polls := false, 0, 0
			account.aws.Handle = func(call awsfake.Call) (any, error) {
				switch request := call.Request.(type) {
				case *sfn.StartExecutionInput:
					started = true
					if !tc.earlierBuild {
						account.instances = nil
					}
					return &sfn.StartExecutionOutput{ExecutionArn: aws.String(fakeBuildExecutionARN)}, nil
				case *sfn.DescribeExecutionInput:
					if !started || aws.ToString(request.ExecutionArn) != fakeBuildExecutionARN || account.vmAMI != nil {
						t.Fatalf("provision made an unexpected DescribeExecution call for %q", aws.ToString(request.ExecutionArn))
					}
					descriptions++
					switch descriptions {
					case 1:
						return nil, &sfntypes.ExecutionDoesNotExist{}
					case 2:
						return &sfn.DescribeExecutionOutput{Status: sfntypes.ExecutionStatusRunning}, nil
					default:
						return &sfn.DescribeExecutionOutput{Status: tc.status}, nil
					}
				case *ec2.DescribeImagesInput:
					if started && request.Owners[0] == "self" {
						ec2Polls++
						if ec2Polls == 2 {
							account.instances = nil
						}
						if ec2Polls > 5 {
							t.Fatal("provision ran past its five EC2 polls before its build wait ended")
						}
						if ec2Polls == 4 && tc.status == sfntypes.ExecutionStatusSucceeded {
							account.vmAMI = &ec2types.Image{ImageId: aws.String("ami-after-visibility-delay"), Name: aws.String(account.settings.VMAMIName), State: ec2types.ImageStatePending}
						}
					}
				}
				return account.handle(call)
			}
			failure := account.environment().provision()
			launched := slices.Contains(account.writes(0), "EC2.RunInstances")
			if tc.status == sfntypes.ExecutionStatusSucceeded {
				if failure != "" || !launched || ec2Polls != 5 {
					t.Errorf("provision returned %q, launched %t, polled EC2 %d times", failure, launched, ec2Polls)
				}
			} else if !strings.Contains(failure, fakeBuildExecutionARN+" ended with status "+string(tc.status)) || launched || ec2Polls != 3 {
				t.Errorf("provision returned %q, launched %t, polled EC2 %d times", failure, launched, ec2Polls)
			}
			wantDescriptions := 3
			if tc.earlierBuild {
				wantDescriptions = 2 // the earlier instance holds the check off until the second poll
			}
			if descriptions != wantDescriptions || len(account.desec.TokensNamed("provision")) != 0 {
				t.Errorf("provision described its execution %d times, run tokens left %d", descriptions, len(account.desec.TokensNamed("provision")))
			}
		})
	}
}

func TestProvisionKeepsWaitingForAnEarlierBuildWithoutDescribingItsExecution(t *testing.T) {
	account := newFakeAccount(t)
	account.parameters[account.settings.BuildParameterPath+"secureboot-certificate"] = fakeParameter{value: "an existing certificate"}
	account.instances = append(account.instances, &fakeInstance{id: "i-earlier-build", name: account.settings.BuildInstanceName, state: "running"})
	polls := 0
	account.aws.Handle = func(call awsfake.Call) (any, error) {
		switch request := call.Request.(type) {
		case *sfn.StartExecutionInput, *sfn.DescribeExecutionInput:
			t.Fatalf("waiting for an earlier build called %s", call.Operation)
		case *ec2.DescribeImagesInput:
			if request.Owners[0] == "self" {
				polls++
				if polls == 3 {
					account.vmAMI = &ec2types.Image{ImageId: aws.String("ami-from-existing-build"), Name: aws.String(account.settings.VMAMIName), State: ec2types.ImageStatePending}
				}
			}
		}
		return account.handle(call)
	}
	if failure := account.environment().provision(); failure != "" || polls != 4 || !slices.Contains(account.writes(0), "EC2.RunInstances") {
		t.Errorf("provision returned %q, polled for a VM AMI %d times, wrote %v", failure, polls, account.writes(0))
	}
}

func TestProvisionStopsForAParameterOfAGoneVM(t *testing.T) {
	account := newFakeAccount(t)
	account.parameters[account.settings.VMParameterPath+"dkim-public-key"] = fakeParameter{value: "a public key for an old VM"}
	failure := account.environment().provision()
	if !strings.Contains(failure, "dkim-public-key of a VM that no longer exists") || !strings.Contains(failure, "deprovision") {
		t.Errorf("provision returned %q", failure)
	}
	if writes := account.writes(0); len(writes) != 0 || len(account.prompts) != 0 {
		t.Errorf("provision wrote %v and asked %v", writes, account.prompts)
	}
}

func TestProvisionAdoptsOnlyKMSGeneratedSigningKeys(t *testing.T) {
	for _, origin := range []kmstypes.OriginType{kmstypes.OriginTypeExternal, kmstypes.OriginTypeAwsKms} {
		t.Run(string(origin), func(t *testing.T) {
			account := newFakeAccount(t)
			// Use the PCR key so the fixture needs no Secure Boot public half.
			key := &fakeKey{id: "existing-key", policy: `{"Statement":[]}`, spec: kmstypes.KeySpecRsa2048, usage: kmstypes.KeyUsageTypeSignVerify, origin: origin, state: kmstypes.KeyStateEnabled}
			account.keys[key.id] = key
			account.aliases[account.settings.PCRKey] = key.id
			failure := account.environment().provision()
			writes := account.writes(0)
			if origin == kmstypes.OriginTypeExternal {
				if !strings.Contains(failure, account.settings.PCRKey) || !strings.Contains(failure, "origin EXTERNAL") || slices.Contains(writes, "KMS.PutKeyPolicy") || key.policy != `{"Statement":[]}` {
					t.Errorf("provision returned %q and wrote %v with an imported key", failure, writes)
				}
			} else {
				if failure != "" || account.aliases[account.settings.PCRKey] != key.id || !slices.Contains(writes, "KMS.PutKeyPolicy") {
					t.Errorf("provision returned %q and wrote %v with a KMS-generated key", failure, writes)
				}
				if key.policy != `{"Statement":[{"Action":"kms:*","Effect":"Allow","Principal":{"AWS":"arn:aws:iam::123456789012:root"},"Resource":"*"},`+
					`{"Action":"kms:Sign","Condition":{"ArnNotEquals":{"aws:PrincipalArn":"arn:aws:iam::123456789012:role/sealed-go-linux-build"}},"Effect":"Deny","Principal":{"AWS":"*"},"Resource":"*"}],"Version":"2012-10-17"}` {
					t.Errorf("the key policy is %s", key.policy)
				}
			}
		})
	}
}

func TestProvisionStartsOnePublisherAndAsksForNoSecretBeforeABuilderIsPublished(t *testing.T) {
	account := newFakeAccount(t)
	delete(account.parameters, account.settings.BuildParameterPath+account.settings.BuilderDigestParameter)
	account.answers = nil
	failure := account.environment().provision()
	writes := account.writes(0)
	if !strings.Contains(failure, "first builder") || !slices.Contains(writes, "SFN.StartExecution") || !slices.Contains(writes, "KMS.CreateKey") || account.stack.parameters["BuilderKey"] != account.settings.BuilderKey ||
		slices.Contains(writes, "SSM.PutParameter /sealed-go-linux-vm/pending-secrets") {
		t.Errorf("provision returned %q and wrote %v", failure, writes)
	}
	recorded := len(account.aws.Calls)
	account.environment().provision()
	if again := account.writes(recorded); slices.Contains(again, "SFN.StartExecution") {
		t.Errorf("a second run wrote %v", again)
	}
}

func TestProvisionStopsBeforeABuildWithoutWhatTheReleaseTestTakes(t *testing.T) {
	for name, missing := range map[string]struct {
		remove func(*fakeAccount)
		want   string
	}{
		"domain": {func(account *fakeAccount) { account.settings.ReleaseTestDomain = nil }, "RELEASE_TEST_DOMAIN"},
		"key": {func(account *fakeAccount) {
			delete(account.parameters, account.settings.BuildParameterPath+account.settings.ReleaseTestTailscaleKeyParameter)
		}, "set-release-test-tailscale-key"},
		"ephemeral key": {func(account *fakeAccount) {
			delete(account.parameters, account.settings.BuildParameterPath+account.settings.ReleaseTestEphemeralTailscaleKeyParameter)
		}, "set-release-test-ephemeral-tailscale-key"},
	} {
		t.Run(name, func(t *testing.T) {
			account := newFakeAccount(t)
			missing.remove(account)
			calls := len(account.aws.Calls)
			failure := account.environment().provision()
			if !strings.Contains(failure, missing.want) || len(account.writes(calls)) != 0 {
				t.Errorf("provision gave %q and wrote %v", failure, account.writes(calls))
			}
		})
	}
}
