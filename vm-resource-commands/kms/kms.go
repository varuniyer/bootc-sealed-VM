// Package kms makes the Secure Boot, PCR, image, RPM cache, and builder keys, keeps their key
// policies, and reads their public halves. KMS keeps each private half.
package kms

import (
	"commands"

	"vm-resources/machine"
	"vm-resources/settings"
)

// SigningKey is one signing key, named by its alias, with its KMS key spec. VMHoldsPublicHalf marks
// a key whose public half a VM keeps from its creation or its image, so only a new VM takes another
// key in its place.
type SigningKey struct {
	Alias             string
	Spec              string
	Description       string
	VMHoldsPublicHalf bool
}

// SigningKeys returns the four signing keys that settings name.
func SigningKeys(deploymentSettings settings.Settings) []SigningKey {
	return []SigningKey{
		{deploymentSettings.SecurebootKey, "RSA_2048", "Signs each release's kernel for Secure Boot", true},
		{deploymentSettings.PCRKey, "RSA_2048", "Signs the PCR policy of each release", true},
		{deploymentSettings.ImageKey, "ECC_NIST_P256", "Signs each release's manifest", true},
		{deploymentSettings.RPMCacheKey, "ECC_NIST_P256", "Signs each entry in the RPM bucket", false},
	}
}

// BuilderKey returns the key that signs the builder image, apart from SigningKeys because its
// policy differs.
func BuilderKey(deploymentSettings settings.Settings) SigningKey {
	return SigningKey{deploymentSettings.BuilderKey, "ECC_NIST_P256", "Signs the builder image", false}
}

// Policy returns the key policy of every key of SigningKeys, under which only the build
// instances' role signs.
func Policy(accountID string) string {
	return signerPolicy(accountID, string(commands.AppendQuoted(nil, "arn:aws:iam::"+accountID+":role/sealed-go-linux-build")))
}

// BuilderPolicy returns the builder key's policy, under which only the publisher instances' role and
// the principal of callerARN sign.
func BuilderPolicy(accountID string, callerARN string) string {
	return signerPolicy(accountID, string(append(commands.AppendQuoted(append(commands.AppendQuoted([]byte("["),
		"arn:aws:iam::"+accountID+":role/sealed-go-linux-publisher"), ','), callerARN), ']')))
}

// signerPolicy lets IAM policies grant every action, and its explicit deny of kms:Sign to every
// principal outside the JSON value signers overrides any grant. aws:PrincipalArn lets it name a
// role before the role exists.
func signerPolicy(accountID string, signers string) string {
	out := []byte(`{"Statement":[{"Action":"kms:*","Effect":"Allow","Principal":{"AWS":`)
	out = commands.AppendQuoted(out, "arn:aws:iam::"+accountID+":root")
	out = append(out, `},"Resource":"*"},{"Action":"kms:Sign","Condition":{"ArnNotEquals":{"aws:PrincipalArn":`+signers...)
	out = append(out, `}},"Effect":"Deny","Principal":{"AWS":"*"},"Resource":"*"}],"Version":"2012-10-17"}`...)
	return string(out)
}

// EnsureKey creates key under policy while no key carries its alias, and otherwise puts policy on
// the key while its policy differs. It refuses a key that carries the alias and is not one EnsureKey
// would create, such as a key whose material someone imported and so also holds outside KMS.
func EnsureKey(key SigningKey, policy string) string {
	const signingUsage = "SIGN_VERIFY"
	metadata, found, failure := machine.DescribeKey(key.Alias)
	if failure != "" {
		return failure
	}
	if !found {
		keyID, createFailure := machine.CreateKey(key.Spec, signingUsage, key.Description, policy)
		if createFailure != "" {
			return createFailure
		}
		return machine.CreateAlias(key.Alias, keyID)
	}
	if metadata.Origin != "AWS_KMS" || metadata.MultiRegion || metadata.KeySpec != key.Spec || metadata.KeyUsage != signingUsage {
		multiRegion := "false"
		if metadata.MultiRegion {
			multiRegion = "true"
		}
		return "the key that carries the alias has origin " + metadata.Origin + ", multi-Region " + multiRegion + ", spec " + metadata.KeySpec +
			", and usage " + metadata.KeyUsage + ". The alias takes only a key of origin AWS_KMS, multi-Region false, spec " + key.Spec +
			", and usage " + signingUsage + ". Delete the alias, and the next run makes a new key"
	}
	return PutPolicyIfChanged(metadata.KeyID, policy)
}

// PutPolicyIfChanged puts policy on the key keyID while its policy differs. GetKeyPolicy and
// PutKeyPolicy refuse an alias, so each takes the key's ID.
func PutPolicyIfChanged(keyID string, policy string) string {
	existing, failure := machine.GetKeyPolicy(keyID)
	if failure != "" {
		return failure
	}
	// KMS stores a policy in its own layout, so the two compare as JSON values.
	if commands.SameDocument(existing, policy) {
		return ""
	}
	return machine.PutKeyPolicy(keyID, policy)
}

// ScheduleKeyDeletionUnlessPending schedules the deletion of the key that alias names after KMS's 7-day
// minimum, unless KMS already has, and then deletes the alias. It changes nothing while no key
// carries alias.
func ScheduleKeyDeletionUnlessPending(alias string) string {
	metadata, found, failure := machine.DescribeKey(alias)
	if failure != "" || !found {
		return failure
	}
	if metadata.KeyState != "PendingDeletion" {
		scheduleFailure := machine.ScheduleKeyDeletion(metadata.KeyID, 7)
		if scheduleFailure != "" {
			return "scheduling the deletion of " + alias + ": " + scheduleFailure
		}
	}
	return machine.DeleteAlias(alias)
}
