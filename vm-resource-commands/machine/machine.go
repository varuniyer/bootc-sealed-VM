// Package machine holds the calls of vm-resources that reach outside the program: files, the
// terminal, the clock, cryptographic primitives, the network, and AWS.
package machine

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
)

var (
	signalContext = context.Background()
	stopSignals   = context.CancelFunc(func() {})
	pauseUnit     = time.Second
	logWriter     = io.Writer(os.Stderr)
	// awsConfig is the configuration that LoadAWS and UseAWSConfig install for the AWS calls.
	awsConfig       *aws.Config
	awsConfigIsFake bool
)

// Start makes the context that SIGINT, SIGTERM, and SIGHUP cancel, under which every call runs
// that a signal may interrupt.
func Start() {
	signalContext, stopSignals = signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
}

// Stop restores the default handling of the signals that Start catches.
func Stop() {
	stopSignals()
}

// callContext returns the context of one call. A detached call runs whatever signal arrives and
// ends after timeoutSeconds, and the others end at a signal.
func callContext(detached bool, timeoutSeconds int) (context.Context, context.CancelFunc) {
	if detached {
		return context.WithTimeout(context.WithoutCancel(signalContext), time.Duration(timeoutSeconds)*time.Second)
	}
	return context.WithCancel(signalContext)
}

func failureOf(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

func ReadFile(path string) (string, bool) {
	content, err := os.ReadFile(path)
	return string(content), err == nil
}

func Log(text string) {
	fmt.Fprintln(logWriter, text)
}

func WriteStdout(text string) {
	io.WriteString(os.Stdout, text)
}

// Pause waits for the given number of seconds and reports whether the wait ran to its end. A signal ends a wait
// that is not detached at once, and a detached wait runs to its end whatever arrives.
func Pause(seconds int, detached bool) bool {
	timer := time.NewTimer(time.Duration(seconds) * pauseUnit)
	defer timer.Stop()
	if detached {
		<-timer.C
		return true
	}
	select {
	case <-timer.C:
		return true
	case <-signalContext.Done():
		return false
	}
}

// Now returns the time in seconds since the Unix epoch.
func Now() int {
	return int(time.Now().Unix())
}

func SHA256(data []byte) []byte {
	digest := sha256.Sum256(data)
	return digest[:]
}

// RandomBytes returns n bytes from the operating system's random number generator.
func RandomBytes(n int) ([]byte, bool) {
	random := make([]byte, n)
	_, err := rand.Read(random)
	return random, err == nil
}

// UseAWSConfig has AWS calls and LoadAWS use the fake account's config. The returned function
// restores the configuration that was installed before it.
func UseAWSConfig(config aws.Config) func() {
	previous, previousIsFake := awsConfig, awsConfigIsFake
	awsConfig, awsConfigIsFake = &config, true
	return func() { awsConfig, awsConfigIsFake = previous, previousIsFake }
}

// UsePauseUnit makes each second of a Pause last unit, so a test's waits end at once.
func UsePauseUnit(unit time.Duration) {
	pauseUnit = unit
}

// UseLog has Log write to writer in place of standard error.
func UseLog(writer io.Writer) {
	logWriter = writer
}

// KeyValue holds a key and its value from a stack parameter, a stack output, or a Parameter Store
// parameter, whose key is its name below the path that listed it.
type KeyValue struct {
	Key   string
	Value string
}

// CompareKeys orders pairs by the bytes of their keys.
func CompareKeys(a, b KeyValue) int {
	return strings.Compare(a.Key, b.Key)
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

// EmailIdentity holds what SES records for a domain identity that its DNS records derive from: the
// tokens of its Easy DKIM CNAME records, the DNS zone those records point into, which is nil without
// Easy DKIM, and its custom MAIL FROM domain, which is nil while it has none. Verified is set once SES has verified the identity.
type EmailIdentity struct {
	DKIMTokens     []string
	DKIMZone       *string
	MailFromDomain *string
	Verified       bool
}

// SMTPAccessKey is an IAM access key whose secret SES turns into an SMTP password. The secret is
// known only when the key is created.
type SMTPAccessKey struct {
	ID     string
	Secret string
}

// EmailAccount holds what SES records for the account in one Region: whether it lifts the sandbox's
// limits, and the status of AWS's review of a request to lift them, which is nil while no request exists.
type EmailAccount struct {
	ProductionAccess bool
	ReviewStatus     *string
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
	ServerAuth              bool
	NameConstraintsCritical bool
	ExcludeEveryIP          bool
	PermittedDNS            []string
	ExcludedDNS             []string
}
