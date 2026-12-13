package machine

import (
	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/sts"
)

// LoadAWS loads this machine's AWS sign-in for region, which every later AWS call uses, and fails
// while the machine has no sign-in whose credentials AWS's SDK can retrieve.
func LoadAWS(region string) string {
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
