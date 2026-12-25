package machine

import (
	"commands"
	"encoding/base64"
	"errors"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/cloudformation"
	cloudformationtypes "github.com/aws/aws-sdk-go-v2/service/cloudformation/types"
	"github.com/aws/aws-sdk-go-v2/service/codecommit"
	codecommittypes "github.com/aws/aws-sdk-go-v2/service/codecommit/types"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	ec2types "github.com/aws/aws-sdk-go-v2/service/ec2/types"
	"github.com/aws/aws-sdk-go-v2/service/iam"
	iamtypes "github.com/aws/aws-sdk-go-v2/service/iam/types"
	"github.com/aws/aws-sdk-go-v2/service/kms"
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
)

// LoadAWS loads this machine's AWS sign-in for region, which every later AWS call uses, and fails
// while the machine has no sign-in whose credentials AWS's SDK can retrieve.
func LoadAWS(region string) string {
	if awsConfigIsFake {
		loaded := *awsConfig
		loaded.Region = region
		awsConfig = &loaded
		return ""
	}
	loaded, err := config.LoadDefaultConfig(signalContext, config.WithRegion(region))
	if err != nil {
		return err.Error()
	}
	if _, err := loaded.Credentials.Retrieve(signalContext); err != nil {
		return "this machine has no AWS sign-in, so sign in with aws login first: " + err.Error()
	}
	awsConfig = &loaded
	return ""
}

// AccountID returns the ID of the account whose credentials the AWS calls use.
func AccountID() (string, string) {
	identity, err := sts.NewFromConfig(*awsConfig).GetCallerIdentity(signalContext, &sts.GetCallerIdentityInput{})
	if err != nil {
		return "", err.Error()
	}
	return aws.ToString(identity.Account), ""
}

func cloudFormation() *cloudformation.Client {
	return cloudformation.NewFromConfig(*awsConfig)
}

// GetEmailIdentity returns the SES identity of the name, and false while SES holds none.
func GetEmailIdentity(name string) (EmailIdentity, bool, string) {
	fetched, err := sesv2.NewFromConfig(*awsConfig).GetEmailIdentity(signalContext, &sesv2.GetEmailIdentityInput{EmailIdentity: aws.String(name)})
	var notFound *sesv2types.NotFoundException
	if errors.As(err, &notFound) {
		return EmailIdentity{}, false, ""
	}
	if err != nil {
		return EmailIdentity{}, false, err.Error()
	}
	identity := EmailIdentity{Verified: fetched.VerifiedForSendingStatus}
	if fetched.DkimAttributes != nil {
		identity.DKIMTokens = fetched.DkimAttributes.Tokens
		identity.DKIMZone = fetched.DkimAttributes.SigningHostedZone
	}
	if fetched.MailFromAttributes != nil {
		identity.MailFromDomain = fetched.MailFromAttributes.MailFromDomain
	}
	return identity, true, ""
}

// CreateEmailIdentity creates the SES domain identity of the name, which signs with Easy DKIM.
func CreateEmailIdentity(name string) string {
	_, err := sesv2.NewFromConfig(*awsConfig).CreateEmailIdentity(signalContext, &sesv2.CreateEmailIdentityInput{EmailIdentity: aws.String(name)})
	if err != nil {
		return err.Error()
	}
	return ""
}

// PutEmailIdentityMailFromDomain sets the custom MAIL FROM domain of the SES identity of the name.
// SES then sends with amazonses.com as the MAIL FROM domain while the domain's MX record is missing.
func PutEmailIdentityMailFromDomain(name string, mailFromDomain string) string {
	_, err := sesv2.NewFromConfig(*awsConfig).PutEmailIdentityMailFromAttributes(signalContext, &sesv2.PutEmailIdentityMailFromAttributesInput{
		EmailIdentity: aws.String(name), MailFromDomain: aws.String(mailFromDomain), BehaviorOnMxFailure: sesv2types.BehaviorOnMxFailureUseDefaultValue,
	})
	if err != nil {
		return err.Error()
	}
	return ""
}

// FetchPrincipalARN returns the ARN that key policies see as aws:PrincipalArn for the caller, which for a
// role session is the role's ARN.
func FetchPrincipalARN() (string, string) {
	identity, err := sts.NewFromConfig(*awsConfig).GetCallerIdentity(signalContext, &sts.GetCallerIdentityInput{})
	if err != nil {
		return "", err.Error()
	}
	_, session, assumed := strings.Cut(aws.ToString(identity.Arn), ":assumed-role/")
	if !assumed {
		return aws.ToString(identity.Arn), ""
	}
	// The session's ARN lacks the role's path, which GetRole returns.
	name, _, _ := strings.Cut(session, "/")
	role, err := iam.NewFromConfig(*awsConfig).GetRole(signalContext, &iam.GetRoleInput{RoleName: aws.String(name)})
	if err != nil {
		return "", err.Error()
	}
	return aws.ToString(role.Role.Arn), ""
}

// CreateSMTPAccessKey gives the IAM user userName the inline policy policy and one new access key,
// and deletes the keys the user held, creating the user first when it does not exist.
func CreateSMTPAccessKey(userName string, policy string) (SMTPAccessKey, string) {
	client := iam.NewFromConfig(*awsConfig)
	_, err := client.CreateUser(signalContext, &iam.CreateUserInput{UserName: aws.String(userName)})
	var exists *iamtypes.EntityAlreadyExistsException
	if err != nil && !errors.As(err, &exists) {
		return SMTPAccessKey{}, err.Error()
	}
	_, err = client.PutUserPolicy(signalContext, &iam.PutUserPolicyInput{UserName: aws.String(userName), PolicyName: aws.String("send"), PolicyDocument: aws.String(policy)})
	if err != nil {
		return SMTPAccessKey{}, err.Error()
	}
	if err = deleteAccessKeys(client, userName); err != nil {
		return SMTPAccessKey{}, err.Error()
	}
	created, err := client.CreateAccessKey(signalContext, &iam.CreateAccessKeyInput{UserName: aws.String(userName)})
	if err != nil {
		return SMTPAccessKey{}, err.Error()
	}
	return SMTPAccessKey{ID: aws.ToString(created.AccessKey.AccessKeyId), Secret: aws.ToString(created.AccessKey.SecretAccessKey)}, ""
}

// DeleteSMTPUser deletes the IAM user userName with its access keys and inline policy, and succeeds
// when the user does not exist.
func DeleteSMTPUser(userName string) string {
	client := iam.NewFromConfig(*awsConfig)
	var missing *iamtypes.NoSuchEntityException
	err := deleteAccessKeys(client, userName)
	if err == nil {
		_, err = client.DeleteUserPolicy(signalContext, &iam.DeleteUserPolicyInput{UserName: aws.String(userName), PolicyName: aws.String("send")})
	}
	if err == nil {
		_, err = client.DeleteUser(signalContext, &iam.DeleteUserInput{UserName: aws.String(userName)})
	}
	if err != nil && !errors.As(err, &missing) {
		return err.Error()
	}
	return ""
}

func deleteAccessKeys(client *iam.Client, userName string) error {
	listed, err := client.ListAccessKeys(signalContext, &iam.ListAccessKeysInput{UserName: aws.String(userName)})
	if err != nil {
		return err
	}
	for _, key := range listed.AccessKeyMetadata {
		_, err = client.DeleteAccessKey(signalContext, &iam.DeleteAccessKeyInput{UserName: aws.String(userName), AccessKeyId: key.AccessKeyId})
		if err != nil {
			return err
		}
	}
	return nil
}

// Region returns the Region of this machine's AWS configuration.
func Region() string {
	return awsConfig.Region
}

// GetEmailAccount returns the SES account's access to sending in this machine's Region.
func GetEmailAccount() (EmailAccount, string) {
	fetched, err := sesv2.NewFromConfig(*awsConfig).GetAccount(signalContext, &sesv2.GetAccountInput{})
	if err != nil {
		return EmailAccount{}, err.Error()
	}
	account := EmailAccount{ProductionAccess: fetched.ProductionAccessEnabled}
	if fetched.Details != nil && fetched.Details.ReviewDetails != nil {
		account.ReviewStatus = aws.String(string(fetched.Details.ReviewDetails.Status))
	}
	return account, ""
}

// RequestProductionAccess asks AWS to lift the SES sandbox's limits for transactional mail whose
// sender's website is websiteURL, which AWS reviews before it answers.
func RequestProductionAccess(websiteURL string) string {
	_, err := sesv2.NewFromConfig(*awsConfig).PutAccountDetails(signalContext, &sesv2.PutAccountDetailsInput{
		ProductionAccessEnabled: aws.Bool(true), MailType: sesv2types.MailTypeTransactional, WebsiteURL: aws.String(websiteURL), ContactLanguage: sesv2types.ContactLanguageEn,
	})
	if err != nil {
		return err.Error()
	}
	return ""
}

// DescribeStack returns the stack of the name, and false while CloudFormation holds no stack of
// the name, which DescribeStacks reports as a ValidationError, or answers with no stack.
func DescribeStack(name string) (Stack, bool, string) {
	described, err := cloudFormation().DescribeStacks(signalContext, &cloudformation.DescribeStacksInput{StackName: aws.String(name)})
	var apiError smithy.APIError
	if errors.As(err, &apiError) && apiError.ErrorCode() == "ValidationError" && strings.Contains(apiError.ErrorMessage(), "does not exist") {
		return Stack{}, false, ""
	}
	if err != nil {
		return Stack{}, false, err.Error()
	}
	if len(described.Stacks) == 0 {
		return Stack{}, false, ""
	}
	answer := described.Stacks[0]
	stack := Stack{Status: string(answer.StackStatus), StatusReason: aws.ToString(answer.StackStatusReason)}
	for _, parameter := range answer.Parameters {
		stack.Parameters = append(stack.Parameters, KeyValue{Key: aws.ToString(parameter.ParameterKey), Value: aws.ToString(parameter.ParameterValue)})
	}
	for _, output := range answer.Outputs {
		stack.Outputs = append(stack.Outputs, KeyValue{Key: aws.ToString(output.OutputKey), Value: aws.ToString(output.OutputValue)})
	}
	return stack, true, ""
}

// GetOriginalTemplate returns the template body that created or last updated the stack of the
// name, as it was submitted.
func GetOriginalTemplate(name string) (string, string) {
	original, err := cloudFormation().GetTemplate(signalContext, &cloudformation.GetTemplateInput{StackName: aws.String(name), TemplateStage: cloudformationtypes.TemplateStageOriginal})
	if err != nil {
		return "", err.Error()
	}
	return aws.ToString(original.TemplateBody), ""
}

// CreateChangeSet creates a change set of changeSetType, CREATE or UPDATE, from template and
// parameters, with the capability to name IAM resources, and returns its ID.
func CreateChangeSet(stack string, changeSetName string, changeSetType string, template string, parameters []KeyValue) (string, string) {
	var stackParameters []cloudformationtypes.Parameter
	for _, parameter := range parameters {
		stackParameters = append(stackParameters, cloudformationtypes.Parameter{ParameterKey: aws.String(parameter.Key), ParameterValue: aws.String(parameter.Value)})
	}
	created, err := cloudFormation().CreateChangeSet(signalContext, &cloudformation.CreateChangeSetInput{
		StackName: aws.String(stack), ChangeSetName: aws.String(changeSetName), ChangeSetType: cloudformationtypes.ChangeSetType(changeSetType),
		TemplateBody: aws.String(template), Parameters: stackParameters, Capabilities: []cloudformationtypes.Capability{cloudformationtypes.CapabilityCapabilityNamedIam},
	})
	if err != nil {
		return "", err.Error()
	}
	return aws.ToString(created.Id), ""
}

// DescribeChangeSet returns the status of the change set with the ID and the reason AWS gives for
// it.
func DescribeChangeSet(id string) (string, string, string) {
	changeSet, err := cloudFormation().DescribeChangeSet(signalContext, &cloudformation.DescribeChangeSetInput{ChangeSetName: aws.String(id)})
	if err != nil {
		return "", "", err.Error()
	}
	return string(changeSet.Status), aws.ToString(changeSet.StatusReason), ""
}

func DeleteChangeSet(id string) string {
	_, err := cloudFormation().DeleteChangeSet(signalContext, &cloudformation.DeleteChangeSetInput{ChangeSetName: aws.String(id)})
	return failureOf(err)
}

func ExecuteChangeSet(id string) string {
	_, err := cloudFormation().ExecuteChangeSet(signalContext, &cloudformation.ExecuteChangeSetInput{ChangeSetName: aws.String(id)})
	return failureOf(err)
}

func DeleteStack(name string) string {
	_, err := cloudFormation().DeleteStack(signalContext, &cloudformation.DeleteStackInput{StackName: aws.String(name)})
	return failureOf(err)
}

// GetRepository reports whether the CodeCommit repository name exists.
func GetRepository(name string) (bool, string) {
	_, err := codecommit.NewFromConfig(*awsConfig).GetRepository(signalContext, &codecommit.GetRepositoryInput{RepositoryName: aws.String(name)})
	var missing *codecommittypes.RepositoryDoesNotExistException
	if errors.As(err, &missing) {
		return false, ""
	}
	if err != nil {
		return false, err.Error()
	}
	return true, ""
}

func CreateRepository(name string) string {
	_, err := codecommit.NewFromConfig(*awsConfig).CreateRepository(signalContext, &codecommit.CreateRepositoryInput{RepositoryName: aws.String(name)})
	return failureOf(err)
}

// GetBranch fails while the CodeCommit repository lacks branch or AWS refuses to read it.
func GetBranch(repository string, branch string) string {
	_, err := codecommit.NewFromConfig(*awsConfig).GetBranch(signalContext, &codecommit.GetBranchInput{RepositoryName: aws.String(repository), BranchName: aws.String(branch)})
	return failureOf(err)
}

func elasticComputeCloud() *ec2.Client {
	return ec2.NewFromConfig(*awsConfig)
}

func filter(name string, values []string) ec2types.Filter {
	return ec2types.Filter{Name: aws.String(name), Values: values}
}

// DescribeInstancesNamed returns the IDs on the page that nextToken names of the instances whose
// Name tag is name, in states, with the token of the next page, which is empty after the last.
func DescribeInstancesNamed(name string, states []string, nextToken string) ([]string, string, string) {
	var ids []string
	request := &ec2.DescribeInstancesInput{Filters: []ec2types.Filter{filter("tag:Name", []string{name}), filter("instance-state-name", states)}}
	if nextToken != "" {
		request.NextToken = aws.String(nextToken)
	}
	page, err := elasticComputeCloud().DescribeInstances(signalContext, request)
	if err != nil {
		return ids, "", err.Error()
	}
	for _, reservation := range page.Reservations {
		for _, instance := range reservation.Instances {
			ids = append(ids, aws.ToString(instance.InstanceId))
		}
	}
	return ids, aws.ToString(page.NextToken), ""
}

// DescribeInstances returns the instances ids, and fails when EC2 does not know one of them.
func DescribeInstances(ids []string) ([]Instance, string) {
	var instances []Instance
	described, err := elasticComputeCloud().DescribeInstances(signalContext, &ec2.DescribeInstancesInput{InstanceIds: ids})
	if err != nil {
		return instances, err.Error()
	}
	for _, reservation := range described.Reservations {
		for _, instance := range reservation.Instances {
			var devices []BlockDevice
			for _, mapping := range instance.BlockDeviceMappings {
				volumeID := ""
				if mapping.Ebs != nil {
					volumeID = aws.ToString(mapping.Ebs.VolumeId)
				}
				devices = append(devices, BlockDevice{DeviceName: aws.ToString(mapping.DeviceName), VolumeID: volumeID})
			}
			state := ""
			if instance.State != nil {
				state = string(instance.State.Name)
			}
			instances = append(instances, Instance{
				ID: aws.ToString(instance.InstanceId), State: state, InstanceType: string(instance.InstanceType), RootDeviceName: aws.ToString(instance.RootDeviceName), Devices: devices,
			})
		}
	}
	return instances, ""
}

// DescribeVolumeSize returns the size of the volume volumeID in GiB.
func DescribeVolumeSize(volumeID string) (int, string) {
	described, err := elasticComputeCloud().DescribeVolumes(signalContext, &ec2.DescribeVolumesInput{VolumeIds: []string{volumeID}})
	if err != nil {
		return 0, err.Error()
	}
	if len(described.Volumes) == 0 {
		return 0, "EC2 describes no volume " + volumeID
	}
	return int(aws.ToInt32(described.Volumes[0].Size)), ""
}

// DescribeVolumeIDs returns the IDs of the volumes that match every filter.
func DescribeVolumeIDs(filters []commands.Filter) ([]string, string) {
	request := &ec2.DescribeVolumesInput{}
	for _, one := range filters {
		request.Filters = append(request.Filters, filter(one.Name, []string{one.Value}))
	}
	described, err := elasticComputeCloud().DescribeVolumes(signalContext, request)
	if err != nil {
		return nil, err.Error()
	}
	var ids []string
	for _, volume := range described.Volumes {
		ids = append(ids, aws.ToString(volume.VolumeId))
	}
	return ids, ""
}

func DeleteVolume(id string) string {
	_, err := elasticComputeCloud().DeleteVolume(signalContext, &ec2.DeleteVolumeInput{VolumeId: aws.String(id)})
	return failureOf(err)
}

// DescribeSnapshotIDs returns the IDs of owner's snapshots that match every filter.
func DescribeSnapshotIDs(owner string, filters []commands.Filter) ([]string, string) {
	request := &ec2.DescribeSnapshotsInput{OwnerIds: []string{owner}}
	for _, one := range filters {
		request.Filters = append(request.Filters, filter(one.Name, []string{one.Value}))
	}
	described, err := elasticComputeCloud().DescribeSnapshots(signalContext, request)
	if err != nil {
		return nil, err.Error()
	}
	var ids []string
	for _, snapshot := range described.Snapshots {
		ids = append(ids, aws.ToString(snapshot.SnapshotId))
	}
	return ids, ""
}

func DeleteSnapshot(id string) string {
	_, err := elasticComputeCloud().DeleteSnapshot(signalContext, &ec2.DeleteSnapshotInput{SnapshotId: aws.String(id)})
	return failureOf(err)
}

// DescribeImages returns the AMIs that owner owns under name, which may hold EC2's wildcards.
func DescribeImages(owner string, name string) ([]Image, string) {
	var images []Image
	described, err := elasticComputeCloud().DescribeImages(signalContext, &ec2.DescribeImagesInput{Owners: []string{owner}, Filters: []ec2types.Filter{filter("name", []string{name})}})
	if err != nil {
		return images, err.Error()
	}
	for _, image := range described.Images {
		images = append(images, Image{ID: aws.ToString(image.ImageId), State: string(image.State), CreationDate: aws.ToString(image.CreationDate)})
	}
	return images, ""
}

// DescribeAddressesNamed returns the Elastic IP addresses whose Name tag is name.
func DescribeAddressesNamed(name string) ([]Address, string) {
	var addresses []Address
	described, err := elasticComputeCloud().DescribeAddresses(signalContext, &ec2.DescribeAddressesInput{Filters: []ec2types.Filter{filter("tag:Name", []string{name})}})
	if err != nil {
		return addresses, err.Error()
	}
	for _, address := range described.Addresses {
		addresses = append(addresses, Address{AllocationID: aws.ToString(address.AllocationId), PublicIP: aws.ToString(address.PublicIp)})
	}
	return addresses, ""
}

// AllocateAddress allocates an Elastic IP address whose Name tag is nameTag and returns its public IP.
func AllocateAddress(nameTag string) (string, string) {
	allocated, err := elasticComputeCloud().AllocateAddress(signalContext, &ec2.AllocateAddressInput{TagSpecifications: []ec2types.TagSpecification{{
		ResourceType: ec2types.ResourceTypeElasticIp, Tags: []ec2types.Tag{{Key: aws.String("Name"), Value: aws.String(nameTag)}},
	}}})
	if err != nil {
		return "", err.Error()
	}
	return aws.ToString(allocated.PublicIp), ""
}

// DescribeInstanceTypeZones returns the availability zones that offer instanceType.
func DescribeInstanceTypeZones(instanceType string) ([]string, string) {
	var zones []string
	offerings, err := elasticComputeCloud().DescribeInstanceTypeOfferings(signalContext, &ec2.DescribeInstanceTypeOfferingsInput{
		LocationType: ec2types.LocationTypeAvailabilityZone, Filters: []ec2types.Filter{filter("instance-type", []string{instanceType})},
	})
	if err != nil {
		return zones, err.Error()
	}
	for _, offering := range offerings.InstanceTypeOfferings {
		zones = append(zones, aws.ToString(offering.Location))
	}
	return zones, ""
}

func DescribeDefaultSubnets(zones []string) ([]Subnet, string) {
	var subnets []Subnet
	described, err := elasticComputeCloud().DescribeSubnets(signalContext, &ec2.DescribeSubnetsInput{Filters: []ec2types.Filter{
		filter("default-for-az", []string{"true"}), filter("availability-zone", zones),
	}})
	if err != nil {
		return subnets, err.Error()
	}
	for _, subnet := range described.Subnets {
		subnets = append(subnets, Subnet{ID: aws.ToString(subnet.SubnetId), Zone: aws.ToString(subnet.AvailabilityZone)})
	}
	return subnets, ""
}

// DeregisterImage deregisters the AMI imageID and deletes its snapshots.
func DeregisterImage(imageID string) string {
	_, err := elasticComputeCloud().DeregisterImage(signalContext, &ec2.DeregisterImageInput{ImageId: aws.String(imageID), DeleteAssociatedSnapshots: aws.Bool(true)})
	return failureOf(err)
}

func RebootInstance(id string) string {
	_, err := elasticComputeCloud().RebootInstances(signalContext, &ec2.RebootInstancesInput{InstanceIds: []string{id}})
	return failureOf(err)
}

func TerminateInstances(ids []string) string {
	_, err := elasticComputeCloud().TerminateInstances(signalContext, &ec2.TerminateInstancesInput{InstanceIds: ids})
	return failureOf(err)
}

// RunInstance launches one instance as spec states, with its network interface as the first, its
// root volume under spec's device name, and its Name tag. It returns the instance's ID.
func RunInstance(spec LaunchSpec) (string, string) {
	launched, err := elasticComputeCloud().RunInstances(signalContext, &ec2.RunInstancesInput{
		ImageId: aws.String(spec.ImageID), InstanceType: ec2types.InstanceType(spec.InstanceType), MinCount: aws.Int32(1), MaxCount: aws.Int32(1),
		NetworkInterfaces:  []ec2types.InstanceNetworkInterfaceSpecification{{NetworkInterfaceId: aws.String(spec.NetworkInterfaceID), DeviceIndex: aws.Int32(0)}},
		Placement:          &ec2types.Placement{GroupName: aws.String(spec.PlacementGroup)},
		IamInstanceProfile: &ec2types.IamInstanceProfileSpecification{Name: aws.String(spec.InstanceProfile)},
		BlockDeviceMappings: []ec2types.BlockDeviceMapping{{DeviceName: aws.String(spec.RootDeviceName), Ebs: &ec2types.EbsBlockDevice{
			VolumeSize: aws.Int32(int32(spec.VolumeSize)), VolumeType: ec2types.VolumeType(spec.VolumeType),
		}}},
		MetadataOptions:   &ec2types.InstanceMetadataOptionsRequest{HttpTokens: ec2types.HttpTokensStateRequired, HttpPutResponseHopLimit: aws.Int32(int32(spec.HopLimit))},
		TagSpecifications: []ec2types.TagSpecification{{ResourceType: ec2types.ResourceTypeInstance, Tags: []ec2types.Tag{{Key: aws.String("Name"), Value: aws.String(spec.NameTag)}}}},
	})
	if err != nil {
		return "", err.Error()
	}
	return aws.ToString(launched.Instances[0].InstanceId), ""
}

// ConsoleOutput returns the newest serial console output of the instance, which EC2 holds as its last
// 64 KiB, and none until EC2 registers a new instance's ID.
func ConsoleOutput(id string) (string, string) {
	output, err := elasticComputeCloud().GetConsoleOutput(signalContext, &ec2.GetConsoleOutputInput{InstanceId: aws.String(id), Latest: aws.Bool(true)})
	var apiError smithy.APIError
	if errors.As(err, &apiError) && apiError.ErrorCode() == "InvalidInstanceID.NotFound" {
		return "", ""
	}
	if err != nil {
		return "", err.Error()
	}
	decoded, err := base64.StdEncoding.DecodeString(aws.ToString(output.Output))
	if err != nil {
		return "", "the console output of " + id + " is no base64: " + err.Error()
	}
	return string(decoded), ""
}

// DescribeKey returns the metadata of the key that alias names, and found false while no key
// carries alias. A key pending deletion keeps its alias until the alias is deleted.
func DescribeKey(alias string) (KeyMetadata, bool, string) {
	described, err := kms.NewFromConfig(*awsConfig).DescribeKey(signalContext, &kms.DescribeKeyInput{KeyId: aws.String(alias)})
	var missing *kmstypes.NotFoundException
	if errors.As(err, &missing) {
		return KeyMetadata{}, false, ""
	}
	if err != nil {
		return KeyMetadata{}, false, err.Error()
	}
	metadata := described.KeyMetadata
	return KeyMetadata{
		KeyID: aws.ToString(metadata.KeyId), Origin: string(metadata.Origin), KeySpec: string(metadata.KeySpec),
		KeyUsage: string(metadata.KeyUsage), KeyState: string(metadata.KeyState), MultiRegion: aws.ToBool(metadata.MultiRegion),
	}, true, ""
}

// CreateKey creates a key of spec and usage under description and policy, and returns its ID.
func CreateKey(spec string, usage string, description string, policy string) (string, string) {
	created, err := kms.NewFromConfig(*awsConfig).CreateKey(signalContext, &kms.CreateKeyInput{
		KeySpec: kmstypes.KeySpec(spec), KeyUsage: kmstypes.KeyUsageType(usage), Description: aws.String(description), Policy: aws.String(policy),
	})
	if err != nil {
		return "", err.Error()
	}
	return aws.ToString(created.KeyMetadata.KeyId), ""
}

func CreateAlias(alias string, keyID string) string {
	_, err := kms.NewFromConfig(*awsConfig).CreateAlias(signalContext, &kms.CreateAliasInput{AliasName: aws.String(alias), TargetKeyId: aws.String(keyID)})
	return failureOf(err)
}

// GetKeyPolicy returns the default policy of the key keyID, which must be an ID and not an alias.
func GetKeyPolicy(keyID string) (string, string) {
	fetched, err := kms.NewFromConfig(*awsConfig).GetKeyPolicy(signalContext, &kms.GetKeyPolicyInput{KeyId: aws.String(keyID), PolicyName: aws.String("default")})
	if err != nil {
		return "", err.Error()
	}
	return aws.ToString(fetched.Policy), ""
}

// PutKeyPolicy makes policy the default policy of the key keyID, which must be an ID and not an
// alias.
func PutKeyPolicy(keyID string, policy string) string {
	_, err := kms.NewFromConfig(*awsConfig).PutKeyPolicy(signalContext, &kms.PutKeyPolicyInput{KeyId: aws.String(keyID), PolicyName: aws.String("default"), Policy: aws.String(policy)})
	return failureOf(err)
}

// GetPublicKey returns the public half, in DER, of the key that alias names.
func GetPublicKey(alias string) ([]byte, string) {
	fetched, err := kms.NewFromConfig(*awsConfig).GetPublicKey(signalContext, &kms.GetPublicKeyInput{KeyId: aws.String(alias)})
	if err != nil {
		return nil, err.Error()
	}
	return fetched.PublicKey, ""
}

func ScheduleKeyDeletion(keyID string, days int) string {
	_, err := kms.NewFromConfig(*awsConfig).ScheduleKeyDeletion(signalContext, &kms.ScheduleKeyDeletionInput{KeyId: aws.String(keyID), PendingWindowInDays: aws.Int32(int32(days))})
	return failureOf(err)
}

// DeleteAlias deletes alias and leaves the key it names.
func DeleteAlias(alias string) string {
	_, err := kms.NewFromConfig(*awsConfig).DeleteAlias(signalContext, &kms.DeleteAliasInput{AliasName: aws.String(alias)})
	return failureOf(err)
}

func simpleStorageService() *s3.Client {
	return s3.NewFromConfig(*awsConfig)
}

// DeleteBucketPolicy deletes the policy of bucket, and changes nothing while the bucket is missing.
func DeleteBucketPolicy(bucket string) string {
	_, err := simpleStorageService().DeleteBucketPolicy(signalContext, &s3.DeleteBucketPolicyInput{Bucket: aws.String(bucket)})
	var apiError smithy.APIError
	if err != nil && (!errors.As(err, &apiError) || apiError.ErrorCode() != "NoSuchBucket") {
		return err.Error()
	}
	return ""
}

// ObjectPage holds an S3 page's keys and the token of the next page, which the last page lacks.
type ObjectPage struct {
	Keys      []string
	NextToken *string
}

// ListObjects returns the page of bucket's objects that nextToken names, and false while the
// bucket is missing.
func ListObjects(bucket string, nextToken string) (ObjectPage, bool, string) {
	var page ObjectPage
	request := &s3.ListObjectsV2Input{Bucket: aws.String(bucket)}
	if nextToken != "" {
		request.ContinuationToken = aws.String(nextToken)
	}
	response, err := simpleStorageService().ListObjectsV2(signalContext, request)
	var missing *s3types.NoSuchBucket
	if errors.As(err, &missing) {
		return page, false, ""
	}
	if err != nil {
		return page, false, err.Error()
	}
	for _, object := range response.Contents {
		page.Keys = append(page.Keys, aws.ToString(object.Key))
	}
	page.NextToken = response.NextContinuationToken
	return page, true, ""
}

// DeleteObjects deletes the objects keys of bucket in one request, which takes at most the 1000
// keys of one ListObjects page. S3 answers a key it kept, as under a bucket policy that denies the
// deletion, in the answer's Errors, and the failure names the first such key and its code.
func DeleteObjects(bucket string, keys []string) string {
	var objects []s3types.ObjectIdentifier
	for _, key := range keys {
		objects = append(objects, s3types.ObjectIdentifier{Key: aws.String(key)})
	}
	deleted, err := simpleStorageService().DeleteObjects(signalContext, &s3.DeleteObjectsInput{Bucket: aws.String(bucket), Delete: &s3types.Delete{Objects: objects, Quiet: aws.Bool(true)}})
	if err != nil {
		return err.Error()
	}
	if len(deleted.Errors) > 0 {
		return "S3 kept the object " + aws.ToString(deleted.Errors[0].Key) + " of the bucket " + bucket + ": " + aws.ToString(deleted.Errors[0].Code)
	}
	return ""
}

func StartExecution(stateMachineARN string) (string, string) {
	started, err := sfn.NewFromConfig(*awsConfig).StartExecution(signalContext, &sfn.StartExecutionInput{StateMachineArn: aws.String(stateMachineARN)})
	if err != nil {
		return "", err.Error()
	}
	return aws.ToString(started.ExecutionArn), ""
}

// DescribeExecution returns the execution's status when Step Functions can see it.
func DescribeExecution(executionARN string) (string, bool, string) {
	described, err := sfn.NewFromConfig(*awsConfig).DescribeExecution(signalContext, &sfn.DescribeExecutionInput{ExecutionArn: aws.String(executionARN)})
	var missing *sfntypes.ExecutionDoesNotExist
	if errors.As(err, &missing) {
		return "", false, ""
	}
	if err != nil {
		return "", false, err.Error()
	}
	return string(described.Status), true, ""
}

// GetParameter returns the decrypted value of the parameter name, and false while Parameter Store
// lacks it.
func GetParameter(name string) (string, bool, string) {
	fetched, err := ssm.NewFromConfig(*awsConfig).GetParameter(signalContext, &ssm.GetParameterInput{Name: aws.String(name), WithDecryption: aws.Bool(true)})
	var missing *ssmtypes.ParameterNotFound
	if errors.As(err, &missing) {
		return "", false, ""
	}
	if err != nil {
		return "", false, err.Error()
	}
	return aws.ToString(fetched.Parameter.Value), true, ""
}

// GetParametersByPath returns the page of the parameters directly under path that nextToken names,
// decrypted, with the token of the next page, which is empty after the last.
func GetParametersByPath(path string, nextToken string) ([]KeyValue, string, string) {
	var parameters []KeyValue
	request := &ssm.GetParametersByPathInput{Path: aws.String(path), WithDecryption: aws.Bool(true)}
	if nextToken != "" {
		request.NextToken = aws.String(nextToken)
	}
	page, err := ssm.NewFromConfig(*awsConfig).GetParametersByPath(signalContext, request)
	if err != nil {
		return parameters, "", err.Error()
	}
	for _, parameter := range page.Parameters {
		parameters = append(parameters, KeyValue{Key: strings.TrimPrefix(aws.ToString(parameter.Name), path), Value: aws.ToString(parameter.Value)})
	}
	return parameters, aws.ToString(page.NextToken), ""
}

// PutParameter writes value to the parameter name, as a SecureString when secure is set, as an AMI
// ID that Parameter Store validates when imageID is set, and replaces any value the parameter held.
func PutParameter(name string, value string, secure bool, imageID bool) string {
	request := &ssm.PutParameterInput{Name: aws.String(name), Type: ssmtypes.ParameterTypeString, Overwrite: aws.Bool(true), Value: aws.String(value)}
	if secure {
		request.Type = ssmtypes.ParameterTypeSecureString
	}
	if imageID {
		request.DataType = aws.String("aws:ec2:image")
	}
	if _, err := ssm.NewFromConfig(*awsConfig).PutParameter(signalContext, request); err != nil {
		return err.Error()
	}
	return ""
}

// DeleteParameters deletes the parameters names, at most 10, and skips each one Parameter Store
// lacks.
func DeleteParameters(names []string) string {
	if _, err := ssm.NewFromConfig(*awsConfig).DeleteParameters(signalContext, &ssm.DeleteParametersInput{Names: names}); err != nil {
		return err.Error()
	}
	return ""
}
