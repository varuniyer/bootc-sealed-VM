// Package machine holds the calls of vm-resources that reach outside the program: files, the
// terminal, the clock, cryptographic primitives, the network, and AWS.
package machine

// Parameter is one Parameter Store parameter: its full name and its value.
type Parameter struct {
	Name  string
	Value string
}

// KeyValue is one key and its value, as a CloudFormation parameter or output holds them.
type KeyValue struct {
	Key   string
	Value string
}

// BlockDevice is one EBS volume that an instance holds, under its device name.
type BlockDevice struct {
	DeviceName string
	VolumeID   string
}

// Instance is one EC2 instance.
type Instance struct {
	ID             string
	State          string
	InstanceType   string
	RootDeviceName string
	Devices        []BlockDevice
}

// Image is one AMI.
type Image struct {
	ID           string
	State        string
	CreationDate string
}

// Address is one Elastic IP address.
type Address struct {
	AllocationID string
	PublicIP     string
}

// Subnet is one default subnet and its availability zone.
type Subnet struct {
	ID   string
	Zone string
}

// KeyMetadata is what KMS describes of one key.
type KeyMetadata struct {
	KeyID       string
	Origin      string
	KeySpec     string
	KeyUsage    string
	KeyState    string
	MultiRegion bool
}

// Stack is one CloudFormation stack: its status, the reason AWS gives for it, its parameters, and
// its outputs.
type Stack struct {
	Status       string
	StatusReason string
	Parameters   []KeyValue
	Outputs      []KeyValue
}

// LaunchSpec is every field of the VM's RunInstances request that the caller decides.
type LaunchSpec struct {
	ImageID            string
	InstanceType       string
	NetworkInterfaceID string
	PlacementGroup     string
	InstanceProfile    string
	RootDeviceName     string
	VolumeType         string
	NameTag            string
	VolumeSize         int
	HopLimit           int
}

// CertificateSpec is every field of a certificate that the caller decides. The issuer equals the
// subject, and the serial number and the start of validity come from the call that signs it.
type CertificateSpec struct {
	CommonName              string
	ValidDays               int
	IsCA                    bool
	MaxPathLenZero          bool
	CertSign                bool
	ServerAuth              bool
	NameConstraintsCritical bool
	ExcludeEveryIP          bool
	PermittedDNS            []string
	ExcludedDNS             []string
}
