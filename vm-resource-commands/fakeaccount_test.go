package resources

import (
	"commands"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/cloudformation"
	cloudformationtypes "github.com/aws/aws-sdk-go-v2/service/cloudformation/types"
	"github.com/aws/aws-sdk-go-v2/service/codecommit"
	codecommittypes "github.com/aws/aws-sdk-go-v2/service/codecommit/types"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	ec2types "github.com/aws/aws-sdk-go-v2/service/ec2/types"
	"github.com/aws/aws-sdk-go-v2/service/iam"
	iamtypes "github.com/aws/aws-sdk-go-v2/service/iam/types"
	awskms "github.com/aws/aws-sdk-go-v2/service/kms"
	kmstypes "github.com/aws/aws-sdk-go-v2/service/kms/types"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	s3types "github.com/aws/aws-sdk-go-v2/service/s3/types"
	"github.com/aws/aws-sdk-go-v2/service/sesv2"
	sesv2types "github.com/aws/aws-sdk-go-v2/service/sesv2/types"
	"github.com/aws/aws-sdk-go-v2/service/sfn"
	sfntypes "github.com/aws/aws-sdk-go-v2/service/sfn/types"
	"github.com/aws/aws-sdk-go-v2/service/ssm"
	ssmtypes "github.com/aws/aws-sdk-go-v2/service/ssm/types"
	"github.com/aws/aws-sdk-go-v2/service/sts"
	"github.com/aws/smithy-go"

	"vm-resources/internal/awsfake"
	"vm-resources/internal/desecfake"
	"vm-resources/machine"
	"vm-resources/settings"
)

const fakeAccountID = "123456789012"
const fakeBuildExecutionARN = "arn:aws:states:us-east-2:" + fakeAccountID + ":execution:sealed-go-linux-build:build"

type fakeParameter struct {
	value    string
	dataType string
}

type fakeInstance struct {
	id, name, state, instanceType string
	volumeSize                    int32
}

type fakeKey struct {
	id, policy  string
	spec        kmstypes.KeySpec
	usage       kmstypes.KeyUsageType
	origin      kmstypes.OriginType
	multiRegion bool
	state       kmstypes.KeyState
	publicKey   []byte
}

type fakeStack struct {
	status     cloudformationtypes.StackStatus
	template   string
	parameters map[string]string
	outputs    map[string]string
}

type fakeChangeSet struct {
	template   string
	parameters map[string]string
	status     cloudformationtypes.ChangeSetStatus
	reason     string
}

// fakeAccount holds one AWS account and one deSEC account, and answers every call the commands
// make. A started build launches at StartExecution, and its VM AMI then becomes available. console
// holds what the VM's boots have logged.
type fakeAccount struct {
	t               *testing.T
	aws             *awsfake.Fake
	desec           *desecfake.Server
	settings        settings.Settings
	parameters      map[string]fakeParameter
	repositories    map[string]bool
	addresses       []ec2types.Address
	snapshotIDs     []string
	volumeIDs       []string
	instances       []*fakeInstance
	vmAMI           *ec2types.Image
	keys            map[string]*fakeKey
	aliases         map[string]string
	stack           *fakeStack
	changeSets      map[string]*fakeChangeSet
	objectPaths     map[string]bool
	rpmBucketPolicy bool
	emailIdentity   *sesv2.GetEmailIdentityOutput
	smtpUserExists  bool
	smtpPolicy      string
	smtpKeyIDs      []string
	smtpKeysMade    int
	sesAccount      sesv2.GetAccountOutput
	rebootState     int
	console         string
	storedSecrets   map[string]string
	answers         map[string]string
	prompts         []string
	mailAccepted    bool
	nextID          int
}

func newFakeAccount(t *testing.T) *fakeAccount {
	t.Chdir("..")
	deploymentSettings, failure := settings.Load("settings.json")
	if failure != "" {
		t.Fatal(failure)
	}
	deploymentSettings.Domain = "example.org"
	deploymentSettings.ACMEEmail = "acme@example.org"
	deploymentSettings.MailUser = "mailbox"
	deploymentSettings.WebsiteAliasDomains = []string{"example.net", "www.example.org"}
	deploymentSettings.MailAliasDomains = []string{"example.net"}
	deploymentSettings.ReleaseTestDomain = aws.String("test.example")
	account := &fakeAccount{
		t: t, desec: desecfake.New(t, "example.org", "example.net"), settings: deploymentSettings,
		parameters: map[string]fakeParameter{
			deploymentSettings.BuildParameterPath + deploymentSettings.BuilderDigestParameter:                    {value: "sha256:0123"},
			deploymentSettings.BuildParameterPath + deploymentSettings.ReleaseTestTailscaleKeyParameter:          {value: "tskey-auth-test"},
			deploymentSettings.BuildParameterPath + deploymentSettings.ReleaseTestEphemeralTailscaleKeyParameter: {value: "tskey-auth-ephemeral"},
		},
		repositories: map[string]bool{},
		addresses:    []ec2types.Address{{AllocationId: aws.String("eipalloc-1"), PublicIp: aws.String("192.0.2.7")}},
		keys:         map[string]*fakeKey{}, aliases: map[string]string{}, changeSets: map[string]*fakeChangeSet{},
		objectPaths: map[string]bool{"sealed-go-linux-build-logs-" + fakeAccountID + "/" + deploymentSettings.BuildLog: true, "sealed-go-linux-build-rpms-" + fakeAccountID + "/openssl-4.0.3-1.fc46/0123.tar": true},
		answers: map[string]string{
			"gologdb administrative password":          "gologdb password",
			"Tailscale one-time auth key":              "tskey-auth-fake",
			"Mail password for mailbox@example.org":    "mail password",
			"deSEC token-management token":             desecfake.TokenManagementToken,
			"Type sealed-Go-Linux to delete all of it": "sealed-Go-Linux",
		},
	}
	account.aws = &awsfake.Fake{Handle: account.handle}
	account.desec.Records[".example.org TXT"] = []string{`"google-site-verification=x"`, `"v=spf1 a -all"`}
	return account
}

// boot merges the pending secrets into the VM's secret store and logs their boot request, as
// boot-configuration does.
func (account *fakeAccount) boot() {
	var pending map[string]string
	json.Unmarshal([]byte(account.parameter("pending-secrets")), &pending)
	maps.Copy(account.storedSecrets, pending)
	if token, found := pending["boot-request"]; found {
		account.console += "boot-configuration: stored boot request " + token + "\r\n"
	}
}

// environment installs machine's test hooks over the fake account and returns the commands'
// environment. Its prompts answer from answers, and its mail server accepts a password while
// mailAccepted is set.
func (account *fakeAccount) environment() environment {
	account.t.Cleanup(machine.UseAWSConfig(account.aws.Config()))
	machine.UsePauseUnit(time.Millisecond)
	machine.UseLog(testWriter{account.t})
	machine.UseTerminal(func(label string, _ bool) (string, string) {
		account.prompts = append(account.prompts, label)
		value, found := account.answers[label]
		if !found {
			account.t.Fatalf("an unexpected prompt %q", label)
		}
		return value, ""
	})
	machine.UseMail(func(string, string, string) bool { return account.mailAccepted })
	return environment{settings: account.settings, desecAPI: account.desec.URL}
}

type testWriter struct{ t *testing.T }

func (writer testWriter) Write(content []byte) (int, error) {
	writer.t.Log(strings.TrimSpace(string(content)))
	return len(content), nil
}

// writes returns the operations of the calls since index that change AWS.
func (account *fakeAccount) writes(index int) []string {
	var operations []string
	for _, call := range account.aws.Calls[index:] {
		if !strings.HasPrefix(call.Operation, "Describe") && !strings.HasPrefix(call.Operation, "Get") && !strings.HasPrefix(call.Operation, "List") {
			operations = append(operations, call.Service+"."+call.Operation)
		}
	}
	return operations
}

func (account *fakeAccount) parameter(key string) string {
	return account.parameters[account.settings.VMParameterPath+key].value
}

func (account *fakeAccount) newID(prefix string) string {
	account.nextID++
	return fmt.Sprintf("%s-%d", prefix, account.nextID)
}

func filterValues(filters []ec2types.Filter, name string) []string {
	for _, filter := range filters {
		if aws.ToString(filter.Name) == name {
			return filter.Values
		}
	}
	return nil
}

func (account *fakeAccount) keyFor(id string) (*fakeKey, error) {
	if aliased, found := account.aliases[id]; found {
		id = aliased
	}
	if key, found := account.keys[id]; found {
		return key, nil
	}
	return nil, &kmstypes.NotFoundException{Message: aws.String(id + " does not exist")}
}

func (account *fakeAccount) handle(call awsfake.Call) (any, error) {
	switch request := call.Request.(type) {
	case *codecommit.GetRepositoryInput:
		if !account.repositories[aws.ToString(request.RepositoryName)] {
			return nil, &codecommittypes.RepositoryDoesNotExistException{}
		}
		return &codecommit.GetRepositoryOutput{}, nil
	case *codecommit.CreateRepositoryInput:
		name := aws.ToString(request.RepositoryName)
		if account.repositories[name] {
			return nil, &codecommittypes.RepositoryNameExistsException{}
		}
		account.repositories[name] = true
		return &codecommit.CreateRepositoryOutput{}, nil
	case *codecommit.GetBranchInput:
		if aws.ToString(request.BranchName) != "main" {
			return nil, &codecommittypes.BranchDoesNotExistException{}
		}
		return &codecommit.GetBranchOutput{}, nil
	case *sts.GetCallerIdentityInput:
		return &sts.GetCallerIdentityOutput{Account: aws.String(fakeAccountID), Arn: aws.String("arn:aws:sts::" + fakeAccountID + ":assumed-role/Admin/session")}, nil
	case *ssm.GetParameterInput:
		parameter, found := account.parameters[aws.ToString(request.Name)]
		if !found {
			return nil, &ssmtypes.ParameterNotFound{}
		}
		return &ssm.GetParameterOutput{Parameter: &ssmtypes.Parameter{Name: request.Name, Value: aws.String(parameter.value)}}, nil
	case *ssm.GetParametersInput:
		response := &ssm.GetParametersOutput{}
		for _, name := range request.Names {
			if parameter, found := account.parameters[name]; found {
				response.Parameters = append(response.Parameters, ssmtypes.Parameter{Name: aws.String(name), Value: aws.String(parameter.value)})
			}
		}
		return response, nil
	case *ssm.GetParametersByPathInput:
		response := &ssm.GetParametersByPathOutput{}
		for _, name := range slices.Sorted(maps.Keys(account.parameters)) {
			if rest, found := strings.CutPrefix(name, aws.ToString(request.Path)); found && !strings.Contains(rest, "/") {
				response.Parameters = append(response.Parameters, ssmtypes.Parameter{Name: aws.String(name), Value: aws.String(account.parameters[name].value)})
			}
		}
		return response, nil
	case *ssm.PutParameterInput:
		if aws.ToString(request.Value) == "" {
			return nil, errors.New("ValidationException: the value is empty")
		}
		account.parameters[aws.ToString(request.Name)] = fakeParameter{value: aws.ToString(request.Value), dataType: aws.ToString(request.DataType)}
		return &ssm.PutParameterOutput{}, nil
	case *ssm.DeleteParametersInput:
		for _, name := range request.Names {
			delete(account.parameters, name)
		}
		return &ssm.DeleteParametersOutput{}, nil

	case *ec2.DescribeInstancesInput:
		response := &ec2.DescribeInstancesOutput{}
		names, states := filterValues(request.Filters, "tag:Name"), filterValues(request.Filters, "instance-state-name")
		for _, instance := range account.instances {
			if (len(request.InstanceIds) > 0 && slices.Contains(request.InstanceIds, instance.id)) || (len(request.InstanceIds) == 0 && slices.Contains(names, instance.name) && slices.Contains(states, instance.state)) {
				response.Reservations = append(response.Reservations, ec2types.Reservation{Instances: []ec2types.Instance{{
					InstanceId: aws.String(instance.id), InstanceType: ec2types.InstanceType(instance.instanceType), State: &ec2types.InstanceState{Name: ec2types.InstanceStateName(instance.state)},
					RootDeviceName: aws.String("/dev/sda1"), BlockDeviceMappings: []ec2types.InstanceBlockDeviceMapping{{DeviceName: aws.String("/dev/sda1"), Ebs: &ec2types.EbsInstanceBlockDevice{VolumeId: aws.String("vol-" + instance.id)}}},
				}}})
			}
		}
		return response, nil
	case *ec2.DescribeSnapshotsInput:
		response := &ec2.DescribeSnapshotsOutput{}
		if slices.Contains(filterValues(request.Filters, "tag:Name"), commands.ReleaseTestName) {
			for _, id := range account.snapshotIDs {
				response.Snapshots = append(response.Snapshots, ec2types.Snapshot{SnapshotId: aws.String(id)})
			}
		}
		return response, nil
	case *ec2.DeleteSnapshotInput:
		account.snapshotIDs = slices.DeleteFunc(account.snapshotIDs, func(id string) bool { return id == aws.ToString(request.SnapshotId) })
		return &ec2.DeleteSnapshotOutput{}, nil
	case *ec2.DeleteVolumeInput:
		account.volumeIDs = slices.DeleteFunc(account.volumeIDs, func(id string) bool { return id == aws.ToString(request.VolumeId) })
		return &ec2.DeleteVolumeOutput{}, nil
	case *ec2.DescribeVolumesInput:
		if len(request.VolumeIds) == 0 {
			response := &ec2.DescribeVolumesOutput{}
			if !slices.ContainsFunc(commands.DetachedVolumeFilters, func(one commands.Filter) bool {
				return !slices.Contains(filterValues(request.Filters, one.Name), one.Value)
			}) {
				for _, id := range account.volumeIDs {
					response.Volumes = append(response.Volumes, ec2types.Volume{VolumeId: aws.String(id)})
				}
			}
			return response, nil
		}
		for _, instance := range account.instances {
			if request.VolumeIds[0] == "vol-"+instance.id {
				return &ec2.DescribeVolumesOutput{Volumes: []ec2types.Volume{{Size: aws.Int32(instance.volumeSize)}}}, nil
			}
		}
		return nil, errors.New("no such volume")
	case *ec2.RunInstancesInput:
		account.instances = append(account.instances, &fakeInstance{id: account.newID("i"), name: aws.ToString(request.TagSpecifications[0].Tags[0].Value), state: "running", instanceType: string(request.InstanceType), volumeSize: aws.ToInt32(request.BlockDeviceMappings[0].Ebs.VolumeSize)})
		account.storedSecrets = map[string]string{}
		account.boot()
		return &ec2.RunInstancesOutput{Instances: []ec2types.Instance{{InstanceId: aws.String(account.instances[len(account.instances)-1].id)}}}, nil
	case *ec2.RebootInstancesInput:
		account.rebootState = 1
		return &ec2.RebootInstancesOutput{}, nil
	case *ec2.GetConsoleOutputInput:
		if !aws.ToBool(request.Latest) {
			account.t.Error("GetConsoleOutput reads the output of an earlier transition")
		}
		// After a reboot, two reads still see the old output.
		switch account.rebootState {
		case 1, 2:
			account.rebootState++
		case 3:
			account.rebootState = 0
			account.boot()
		}
		return &ec2.GetConsoleOutputOutput{Output: aws.String(base64.StdEncoding.EncodeToString([]byte(account.console)))}, nil
	case *ec2.TerminateInstancesInput:
		for _, instance := range account.instances {
			if slices.Contains(request.InstanceIds, instance.id) {
				instance.state = "terminated"
			}
		}
		return &ec2.TerminateInstancesOutput{}, nil
	case *ec2.DescribeImagesInput:
		response := &ec2.DescribeImagesOutput{}
		if request.Owners[0] == fedoraAccount {
			for index, date := range []string{"2026-11-01T00:00:00.000Z", "2026-12-01T00:00:00.000Z", "2026-10-01T00:00:00.000Z"} {
				response.Images = append(response.Images, ec2types.Image{ImageId: aws.String(fmt.Sprintf("ami-fedora-%d", index)), CreationDate: aws.String(date)})
			}
			return response, nil
		}
		if account.vmAMI != nil && slices.Contains(filterValues(request.Filters, "name"), aws.ToString(account.vmAMI.Name)) {
			response.Images = append(response.Images, *account.vmAMI)
			if account.vmAMI.State == ec2types.ImageStatePending {
				account.vmAMI.State = ec2types.ImageStateAvailable
				for _, instance := range account.instances {
					if instance.name == account.settings.BuildInstanceName {
						instance.state = "terminated"
					}
				}
			}
		}
		return response, nil
	case *ec2.DeregisterImageInput:
		if !aws.ToBool(request.DeleteAssociatedSnapshots) {
			account.t.Error("DeregisterImage keeps the AMI's snapshots")
		}
		account.vmAMI = nil
		return &ec2.DeregisterImageOutput{}, nil
	case *ec2.DescribeAddressesInput:
		return &ec2.DescribeAddressesOutput{Addresses: account.addresses}, nil
	case *ec2.AllocateAddressInput:
		if len(request.TagSpecifications) != 1 || request.TagSpecifications[0].ResourceType != ec2types.ResourceTypeElasticIp ||
			len(request.TagSpecifications[0].Tags) != 1 || aws.ToString(request.TagSpecifications[0].Tags[0].Key) != "Name" ||
			aws.ToString(request.TagSpecifications[0].Tags[0].Value) != "sealed-go-linux-ip" {
			account.t.Fatalf("AllocateAddress took tags %+v", request.TagSpecifications)
		}
		address := ec2types.Address{AllocationId: aws.String(account.newID("eipalloc")), PublicIp: aws.String("192.0.2.8")}
		account.addresses = append(account.addresses, address)
		return &ec2.AllocateAddressOutput{AllocationId: address.AllocationId, PublicIp: address.PublicIp}, nil
	case *ec2.DescribeInstanceTypeOfferingsInput:
		return &ec2.DescribeInstanceTypeOfferingsOutput{InstanceTypeOfferings: []ec2types.InstanceTypeOffering{{Location: aws.String("us-east-2b")}, {Location: aws.String("us-east-2a")}}}, nil
	case *ec2.DescribeSubnetsInput:
		return &ec2.DescribeSubnetsOutput{Subnets: []ec2types.Subnet{
			{SubnetId: aws.String("subnet-b"), AvailabilityZone: aws.String("us-east-2b")}, {SubnetId: aws.String("subnet-a"), AvailabilityZone: aws.String("us-east-2a")},
		}}, nil

	case *awskms.DescribeKeyInput:
		key, err := account.keyFor(aws.ToString(request.KeyId))
		if err != nil {
			return nil, err
		}
		return &awskms.DescribeKeyOutput{KeyMetadata: &kmstypes.KeyMetadata{
			KeyId: aws.String(key.id), KeyState: key.state, KeySpec: key.spec, KeyUsage: key.usage, Origin: key.origin, MultiRegion: aws.Bool(key.multiRegion),
		}}, nil
	case *awskms.CreateKeyInput:
		var public any
		if request.KeySpec == kmstypes.KeySpecEccNistP256 {
			key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
			public = key.Public()
		} else {
			key, _ := rsa.GenerateKey(rand.Reader, 2048)
			public = key.Public()
		}
		der, _ := x509.MarshalPKIXPublicKey(public)
		key := &fakeKey{id: account.newID("key"), policy: aws.ToString(request.Policy), spec: request.KeySpec, usage: request.KeyUsage, origin: kmstypes.OriginTypeAwsKms, state: kmstypes.KeyStateEnabled, publicKey: der}
		account.keys[key.id] = key
		return &awskms.CreateKeyOutput{KeyMetadata: &kmstypes.KeyMetadata{KeyId: aws.String(key.id)}}, nil
	case *awskms.CreateAliasInput:
		account.aliases[aws.ToString(request.AliasName)] = aws.ToString(request.TargetKeyId)
		return &awskms.CreateAliasOutput{}, nil
	case *awskms.GetKeyPolicyInput:
		if strings.HasPrefix(aws.ToString(request.KeyId), "alias/") {
			return nil, errors.New("GetKeyPolicy refuses an alias")
		}
		key, err := account.keyFor(aws.ToString(request.KeyId))
		if err != nil {
			return nil, err
		}
		return &awskms.GetKeyPolicyOutput{Policy: aws.String(key.policy)}, nil
	case *awskms.PutKeyPolicyInput:
		if strings.HasPrefix(aws.ToString(request.KeyId), "alias/") {
			return nil, errors.New("PutKeyPolicy refuses an alias")
		}
		account.keys[aws.ToString(request.KeyId)].policy = aws.ToString(request.Policy)
		return &awskms.PutKeyPolicyOutput{}, nil
	case *awskms.GetPublicKeyInput:
		key, err := account.keyFor(aws.ToString(request.KeyId))
		if err != nil {
			return nil, err
		}
		return &awskms.GetPublicKeyOutput{PublicKey: key.publicKey}, nil
	case *awskms.ScheduleKeyDeletionInput:
		if aws.ToInt32(request.PendingWindowInDays) != 7 {
			account.t.Errorf("a pending window of %d days", aws.ToInt32(request.PendingWindowInDays))
		}
		account.keys[aws.ToString(request.KeyId)].state = kmstypes.KeyStatePendingDeletion
		return &awskms.ScheduleKeyDeletionOutput{}, nil
	case *awskms.DeleteAliasInput:
		delete(account.aliases, aws.ToString(request.AliasName))
		return &awskms.DeleteAliasOutput{}, nil

	case *cloudformation.DescribeStacksInput:
		if account.stack == nil {
			return nil, &smithy.GenericAPIError{Code: "ValidationError", Message: "Stack with id sealed-go-linux does not exist"}
		}
		described := cloudformationtypes.Stack{StackName: aws.String("sealed-go-linux"), StackStatus: account.stack.status}
		for _, key := range slices.Sorted(maps.Keys(account.stack.parameters)) {
			described.Parameters = append(described.Parameters, cloudformationtypes.Parameter{ParameterKey: aws.String(key), ParameterValue: aws.String(account.stack.parameters[key])})
		}
		for _, key := range slices.Sorted(maps.Keys(account.stack.outputs)) {
			described.Outputs = append(described.Outputs, cloudformationtypes.Output{OutputKey: aws.String(key), OutputValue: aws.String(account.stack.outputs[key])})
		}
		return &cloudformation.DescribeStacksOutput{Stacks: []cloudformationtypes.Stack{described}}, nil
	case *cloudformation.GetTemplateInput:
		return &cloudformation.GetTemplateOutput{TemplateBody: aws.String(account.stack.template)}, nil
	case *cloudformation.CreateChangeSetInput:
		parameters := map[string]string{}
		for _, parameter := range request.Parameters {
			parameters[aws.ToString(parameter.ParameterKey)] = aws.ToString(parameter.ParameterValue)
		}
		if account.stack == nil {
			account.stack = &fakeStack{status: cloudformationtypes.StackStatusReviewInProgress}
		}
		if account.stack.status == cloudformationtypes.StackStatusRollbackComplete {
			return nil, &smithy.GenericAPIError{Code: "ValidationError", Message: "Stack:sealed-go-linux is in ROLLBACK_COMPLETE state and can not be updated."}
		}
		changeSet := &fakeChangeSet{template: aws.ToString(request.TemplateBody), parameters: parameters, status: cloudformationtypes.ChangeSetStatusCreateComplete}
		if changeSet.template == account.stack.template && maps.Equal(parameters, account.stack.parameters) {
			changeSet.status, changeSet.reason = cloudformationtypes.ChangeSetStatusFailed, "The submitted information didn't contain changes."
		}
		id := account.newID("changeset")
		account.changeSets[id] = changeSet
		return &cloudformation.CreateChangeSetOutput{Id: aws.String(id)}, nil
	case *cloudformation.DescribeChangeSetInput:
		changeSet := account.changeSets[aws.ToString(request.ChangeSetName)]
		return &cloudformation.DescribeChangeSetOutput{Status: changeSet.status, StatusReason: aws.String(changeSet.reason)}, nil
	case *cloudformation.DeleteChangeSetInput:
		delete(account.changeSets, aws.ToString(request.ChangeSetName))
		return &cloudformation.DeleteChangeSetOutput{}, nil
	case *cloudformation.ExecuteChangeSetInput:
		changeSet := account.changeSets[aws.ToString(request.ChangeSetName)]
		status := cloudformationtypes.StackStatusUpdateComplete
		if account.stack.status == cloudformationtypes.StackStatusReviewInProgress {
			status = cloudformationtypes.StackStatusCreateComplete
		}
		account.stack = &fakeStack{status: status, template: changeSet.template, parameters: changeSet.parameters, outputs: map[string]string{
			"BuildLogBucket": "sealed-go-linux-build-logs-" + fakeAccountID, "BuildRpmBucket": "sealed-go-linux-build-rpms-" + fakeAccountID, "ReleaseBucket": "sealed-go-linux-releases-" + fakeAccountID, "BuildStateMachineArn": "arn:aws:states:us-east-2:" + fakeAccountID + ":stateMachine:sealed-go-linux-build", "PublisherStateMachineArn": "arn:aws:states:us-east-2:" + fakeAccountID + ":stateMachine:sealed-go-linux-publisher", "VmInterface": "eni-1", "VmPlacementGroup": "sealed-go-linux-vm",
		}}
		account.rpmBucketPolicy = true
		return &cloudformation.ExecuteChangeSetOutput{}, nil
	case *cloudformation.DeleteStackInput:
		if len(account.objectPaths) > 0 {
			return nil, errors.New("a bucket of the stack is not empty")
		}
		account.stack = nil
		return &cloudformation.DeleteStackOutput{}, nil

	case *sfn.StartExecutionInput:
		if strings.HasSuffix(aws.ToString(request.StateMachineArn), "-publisher") {
			account.instances = append(account.instances, &fakeInstance{id: account.newID("i"), name: account.settings.PublisherInstanceName, state: "running"})
			return &sfn.StartExecutionOutput{ExecutionArn: aws.String("publisher")}, nil
		}
		account.instances = append(account.instances, &fakeInstance{id: account.newID("i"), name: account.settings.BuildInstanceName, state: "running"})
		account.vmAMI = &ec2types.Image{ImageId: aws.String(account.newID("ami")), Name: aws.String(account.settings.VMAMIName), State: ec2types.ImageStatePending}
		return &sfn.StartExecutionOutput{ExecutionArn: aws.String(fakeBuildExecutionARN)}, nil
	case *sfn.DescribeExecutionInput:
		if aws.ToString(request.ExecutionArn) != fakeBuildExecutionARN {
			return nil, &sfntypes.ExecutionDoesNotExist{}
		}
		return &sfn.DescribeExecutionOutput{Status: sfntypes.ExecutionStatusSucceeded}, nil

	case *s3.ListObjectsV2Input:
		response := &s3.ListObjectsV2Output{}
		for _, path := range slices.Sorted(maps.Keys(account.objectPaths)) {
			if key, found := strings.CutPrefix(path, aws.ToString(request.Bucket)+"/"); found {
				response.Contents = append(response.Contents, s3types.Object{Key: aws.String(key)})
			}
		}
		return response, nil
	case *s3.DeleteBucketPolicyInput:
		if account.stack == nil {
			return nil, &smithy.GenericAPIError{Code: "NoSuchBucket", Message: "The specified bucket does not exist"}
		}
		if aws.ToString(request.Bucket) == "sealed-go-linux-build-rpms-"+fakeAccountID {
			account.rpmBucketPolicy = false
		}
		return &s3.DeleteBucketPolicyOutput{}, nil
	case *s3.DeleteObjectsInput:
		// The stack's policy on the RPM bucket denies s3:DeleteObject to every principal but the build
		// instances' role, and S3 reports a denied key in the response's Errors.
		response := &s3.DeleteObjectsOutput{}
		for _, object := range request.Delete.Objects {
			if account.rpmBucketPolicy && aws.ToString(request.Bucket) == "sealed-go-linux-build-rpms-"+fakeAccountID {
				response.Errors = append(response.Errors, s3types.Error{Key: object.Key, Code: aws.String("AccessDenied")})
				continue
			}
			delete(account.objectPaths, aws.ToString(request.Bucket)+"/"+aws.ToString(object.Key))
		}
		return response, nil

	case *iam.CreateUserInput:
		if account.smtpUserExists {
			return nil, &iamtypes.EntityAlreadyExistsException{}
		}
		account.smtpUserExists = true
		return &iam.CreateUserOutput{}, nil
	case *iam.PutUserPolicyInput:
		account.smtpPolicy = aws.ToString(request.PolicyDocument)
		return &iam.PutUserPolicyOutput{}, nil
	case *iam.ListAccessKeysInput:
		if !account.smtpUserExists {
			return nil, &iamtypes.NoSuchEntityException{}
		}
		var listed []iamtypes.AccessKeyMetadata
		for _, id := range account.smtpKeyIDs {
			listed = append(listed, iamtypes.AccessKeyMetadata{AccessKeyId: aws.String(id)})
		}
		return &iam.ListAccessKeysOutput{AccessKeyMetadata: listed}, nil
	case *iam.DeleteAccessKeyInput:
		account.smtpKeyIDs = slices.DeleteFunc(account.smtpKeyIDs, func(id string) bool { return id == aws.ToString(request.AccessKeyId) })
		return &iam.DeleteAccessKeyOutput{}, nil
	case *iam.CreateAccessKeyInput:
		account.smtpKeysMade++
		id := fmt.Sprintf("AKIAFAKEKEY%09d", account.smtpKeysMade)
		account.smtpKeyIDs = append(account.smtpKeyIDs, id)
		return &iam.CreateAccessKeyOutput{AccessKey: &iamtypes.AccessKey{AccessKeyId: aws.String(id), SecretAccessKey: aws.String("secret-of-" + id)}}, nil
	case *iam.DeleteUserPolicyInput:
		account.smtpPolicy = ""
		return &iam.DeleteUserPolicyOutput{}, nil
	case *iam.DeleteUserInput:
		account.smtpUserExists = false
		return &iam.DeleteUserOutput{}, nil
	case *sesv2.GetAccountInput:
		return &account.sesAccount, nil
	case *sesv2.PutAccountDetailsInput:
		if !aws.ToBool(request.ProductionAccessEnabled) || request.MailType != sesv2types.MailTypeTransactional || aws.ToString(request.WebsiteURL) != "https://"+account.settings.Domain || request.ContactLanguage != sesv2types.ContactLanguageEn {
			return nil, errors.New("the fake account was asked for something else than production access for the domain's website")
		}
		account.sesAccount.Details = &sesv2types.AccountDetails{ReviewDetails: &sesv2types.ReviewDetails{Status: sesv2types.ReviewStatusPending}}
		return &sesv2.PutAccountDetailsOutput{}, nil
	case *sesv2.CreateEmailIdentityInput:
		account.emailIdentity = easyDKIMIdentity("")
		return &sesv2.CreateEmailIdentityOutput{}, nil
	case *sesv2.PutEmailIdentityMailFromAttributesInput:
		account.emailIdentity.MailFromAttributes = &sesv2types.MailFromAttributes{MailFromDomain: request.MailFromDomain}
		return &sesv2.PutEmailIdentityMailFromAttributesOutput{}, nil
	case *sesv2.GetEmailIdentityInput:
		if account.emailIdentity == nil || aws.ToString(request.EmailIdentity) != account.settings.Domain {
			return nil, &sesv2types.NotFoundException{}
		}
		return account.emailIdentity, nil
	}
	account.t.Fatalf("the fake account does not answer %s.%s", call.Service, call.Operation)
	return nil, nil
}
