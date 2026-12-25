package resources

import (
	"strconv"
	"vm-resources/machine"
	"vm-resources/parameters"
	"vm-resources/settings"
	"vm-resources/stack"
)

// fedoraAccount publishes Fedora's AMIs.
const fedoraAccount = "125523088429"

// putBuildInstanceAMIIfChanged points build-instance-ami-id at the newest Fedora cloud AMI of
// BUILD_FEDORA_RELEASE. Parameter Store validates the aws:ec2:image value asynchronously after
// the write, and EC2 resolves the parameter at each launch.
func (env environment) putBuildInstanceAMIIfChanged() string {
	release := strconv.Itoa(env.settings.BuildFedoraRelease)
	images, failure := machine.DescribeImages(fedoraAccount, "Fedora-Cloud-Base-AmazonEC2.aarch64-"+release+"-*")
	if failure != "" {
		return failure
	}
	if len(images) == 0 {
		return "Fedora publishes no cloud AMI of release " + release
	}
	// CreationDate is an ISO 8601 time, which sorts as a string. The first of equal dates wins.
	newest := images[0]
	for i := 1; i < len(images); i++ {
		if newest.CreationDate < images[i].CreationDate {
			newest = images[i]
		}
	}
	path := env.settings.BuildParameterPath
	existing, _, failure := machine.GetParameter(path + parameters.BuildInstanceAMIID)
	if failure != "" || existing == newest.ID {
		return failure
	}
	return machine.PutParameter(path+parameters.BuildInstanceAMIID, newest.ID, false, true)
}

// deployStack makes the stack match infrastructure.yaml and the settings it takes, with the VM's
// network interface in subnet and the address of allocationID.
func (env environment) deployStack(subnet string, allocationID string) string {
	template, ok := machine.ReadFile("infrastructure.yaml")
	if !ok {
		return "infrastructure.yaml cannot be read"
	}
	stackParameters := []machine.KeyValue{
		{Key: "BuildInstanceType", Value: env.settings.BuildInstanceType}, {Key: "TestInstanceType", Value: env.settings.TestInstanceType},
		{Key: "PublisherInstanceType", Value: env.settings.PublisherInstanceType},
		{Key: "RpmCacheKey", Value: env.settings.RPMCacheKey},
		{Key: "VmAmiName", Value: env.settings.VMAMIName}, {Key: "Subnet", Value: subnet}, {Key: "AddressAllocationId", Value: allocationID},
	}
	for _, parameter := range fixedStackParameters(env.settings) {
		stackParameters = append(stackParameters, machine.KeyValue{Key: parameter.parameter, Value: parameter.value})
	}
	return stack.DeployTemplate(template, stackParameters)
}

// fixedStackParameter is a stack parameter that only a new deployment takes, with its setting in
// settings.json and that setting's value.
type fixedStackParameter struct {
	parameter string
	setting   string
	value     string
}

// fixedStackParameters returns each stack parameter that only a new deployment takes, in the order
// of the parameters' names.
func fixedStackParameters(s settings.Settings) []fixedStackParameter {
	return []fixedStackParameter{
		{parameter: "BuildInstanceName", setting: "BUILD_INSTANCE_NAME", value: s.BuildInstanceName},
		{parameter: "BuildLog", setting: "BUILD_LOG", value: s.BuildLog},
		{parameter: "BuildParameterPath", setting: "BUILD_PARAMETER_PATH", value: s.BuildParameterPath},
		{parameter: "BuilderDigestParameter", setting: "BUILDER_DIGEST_PARAMETER", value: s.BuilderDigestParameter},
		{parameter: "BuilderKey", setting: "BUILDER_KEY", value: s.BuilderKey},
		{parameter: "ConfinedRepository", setting: "CONFINED_REPOSITORY", value: s.ConfinedRepository},
		{parameter: "DavidRepository", setting: "DAVID_REPOSITORY", value: s.DavidRepository},
		{parameter: "ErofsVerityImageRepository", setting: "EROFS_VERITY_IMAGE_REPOSITORY", value: s.ErofsVerityImageRepository},
		{parameter: "GologdbRepository", setting: "GOLOGDB_REPOSITORY", value: s.GologdbRepository},
		{parameter: "ImageKey", setting: "IMAGE_KEY", value: s.ImageKey},
		{parameter: "PcrKey", setting: "PCR_KEY", value: s.PCRKey},
		{parameter: "PhcClockSyncRepository", setting: "PHC_CLOCK_SYNC_REPOSITORY", value: s.PHCClockSyncRepository},
		{parameter: "PublisherInstanceName", setting: "PUBLISHER_INSTANCE_NAME", value: s.PublisherInstanceName},
		{parameter: "PublisherLog", setting: "PUBLISHER_LOG", value: s.PublisherLog},
		{parameter: "Repository", setting: "REPOSITORY", value: s.Repository},
		{parameter: "SecurebootKey", setting: "SECUREBOOT_KEY", value: s.SecurebootKey},
		{parameter: "SignedGoBuildRepository", setting: "SIGNED_GO_BUILD_REPOSITORY", value: s.SignedGoBuildRepository},
		{parameter: "SolomailRepository", setting: "SOLOMAIL_REPOSITORY", value: s.SolomailRepository},
		{parameter: "TestInstanceName", setting: "TEST_INSTANCE_NAME", value: s.TestInstanceName},
		{parameter: "VmParameterPath", setting: "VM_PARAMETER_PATH", value: s.VMParameterPath},
		{parameter: "WebsiteRepository", setting: "WEBSITE_REPOSITORY", value: s.WebsiteRepository},
	}
}

const buildLogBucketOutput = "BuildLogBucket"
