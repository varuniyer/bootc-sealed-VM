package machine

import (
	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	"github.com/aws/aws-sdk-go-v2/service/ec2/types"
)

func elasticComputeCloud() *ec2.Client {
	return ec2.NewFromConfig(*awsConfig)
}

func filter(name string, values []string) types.Filter {
	return types.Filter{Name: aws.String(name), Values: values}
}

// DescribeInstancesNamed returns the IDs on the page that nextToken names of the instances whose
// Name tag is name, in states, with the token of the next page, which is empty after the last.
func DescribeInstancesNamed(name string, states []string, nextToken string) ([]string, string, string) {
	var ids []string
	request := &ec2.DescribeInstancesInput{Filters: []types.Filter{filter("tag:Name", []string{name}), filter("instance-state-name", states)}}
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

// DescribeImages returns the AMIs that owner owns under name, which may hold EC2's wildcards.
func DescribeImages(owner string, name string) ([]Image, string) {
	var images []Image
	described, err := elasticComputeCloud().DescribeImages(signalContext, &ec2.DescribeImagesInput{Owners: []string{owner}, Filters: []types.Filter{filter("name", []string{name})}})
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
	described, err := elasticComputeCloud().DescribeAddresses(signalContext, &ec2.DescribeAddressesInput{Filters: []types.Filter{filter("tag:Name", []string{name})}})
	if err != nil {
		return addresses, err.Error()
	}
	for _, address := range described.Addresses {
		addresses = append(addresses, Address{AllocationID: aws.ToString(address.AllocationId), PublicIP: aws.ToString(address.PublicIp)})
	}
	return addresses, ""
}

// AllocateAddress allocates an Elastic IP address whose Name tag is nameTag and returns it.
func AllocateAddress(nameTag string) (string, string) {
	allocated, err := elasticComputeCloud().AllocateAddress(signalContext, &ec2.AllocateAddressInput{TagSpecifications: []types.TagSpecification{{
		ResourceType: types.ResourceTypeElasticIp, Tags: []types.Tag{{Key: aws.String("Name"), Value: aws.String(nameTag)}},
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
		LocationType: types.LocationTypeAvailabilityZone, Filters: []types.Filter{filter("instance-type", []string{instanceType})},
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
	described, err := elasticComputeCloud().DescribeSubnets(signalContext, &ec2.DescribeSubnetsInput{Filters: []types.Filter{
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
// root volume under spec's device name, and its Name tag.
func RunInstance(spec LaunchSpec) string {
	_, err := elasticComputeCloud().RunInstances(signalContext, &ec2.RunInstancesInput{
		ImageId: aws.String(spec.ImageID), InstanceType: types.InstanceType(spec.InstanceType), MinCount: aws.Int32(1), MaxCount: aws.Int32(1),
		NetworkInterfaces:  []types.InstanceNetworkInterfaceSpecification{{NetworkInterfaceId: aws.String(spec.NetworkInterfaceID), DeviceIndex: aws.Int32(0)}},
		Placement:          &types.Placement{GroupName: aws.String(spec.PlacementGroup)},
		IamInstanceProfile: &types.IamInstanceProfileSpecification{Name: aws.String(spec.InstanceProfile)},
		BlockDeviceMappings: []types.BlockDeviceMapping{{DeviceName: aws.String(spec.RootDeviceName), Ebs: &types.EbsBlockDevice{
			VolumeSize: aws.Int32(int32(spec.VolumeSize)), VolumeType: types.VolumeType(spec.VolumeType),
		}}},
		MetadataOptions:   &types.InstanceMetadataOptionsRequest{HttpTokens: types.HttpTokensStateRequired, HttpPutResponseHopLimit: aws.Int32(int32(spec.HopLimit))},
		TagSpecifications: []types.TagSpecification{{ResourceType: types.ResourceTypeInstance, Tags: []types.Tag{{Key: aws.String("Name"), Value: aws.String(spec.NameTag)}}}},
	})
	if err != nil {
		return err.Error()
	}
	return ""
}
