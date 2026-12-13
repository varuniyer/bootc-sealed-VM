package machine

import (
	"errors"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/kms"
	"github.com/aws/aws-sdk-go-v2/service/kms/types"
)

// DescribeKey returns the metadata of the key that alias names, and found false while no key
// carries alias. A key pending deletion keeps its alias until the alias is deleted.
func DescribeKey(alias string) (KeyMetadata, bool, string) {
	described, err := kms.NewFromConfig(*awsConfig).DescribeKey(signalContext, &kms.DescribeKeyInput{KeyId: aws.String(alias)})
	var missing *types.NotFoundException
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
		KeySpec: types.KeySpec(spec), KeyUsage: types.KeyUsageType(usage), Description: aws.String(description), Policy: aws.String(policy),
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
