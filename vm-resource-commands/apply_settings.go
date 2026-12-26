package resources

import (
	"commands"
	"slices"
	"strconv"
	"strings"
	"vm-resources/desec"
	"vm-resources/kms"
	"vm-resources/machine"
	"vm-resources/parameters"
	"vm-resources/prompt"
	"vm-resources/stack"
)

// applySettings makes the running deployment match settings.json, infrastructure.yaml, and the key
// policy, and reboots the VM when it wrote a parameter the VM reads at boot.
// It refuses a setting that only a new VM can take, and a missing key whose public half a VM holds.
func (env environment) applySettings() string {
	s := env.settings
	path := s.VMParameterPath
	vmInstanceID, failure := env.requireVM()
	if failure != "" {
		return failure
	}
	existing, failure := parameters.FetchAll(path)
	if failure != "" {
		return failure
	}
	stackParameters, failure := stack.FetchParameterPairs()
	if failure != "" {
		return failure
	}
	instances, failure := machine.DescribeInstances([]string{vmInstanceID})
	if failure != "" {
		return failure
	}
	if len(instances) == 0 {
		return "EC2 describes no instance " + vmInstanceID
	}
	instance := instances[0]
	volumeSize := 0
	for _, device := range instance.Devices {
		if device.DeviceName == instance.RootDeviceName {
			volumeSize, failure = machine.DescribeVolumeSize(device.VolumeID)
			if failure != "" {
				return failure
			}
		}
	}
	_, vmAMIFound, failure := findVMAMI(s.VMAMIName)
	if failure != "" {
		return failure
	}
	type settingChange struct{ setting, deployed, wanted string }
	changes := []settingChange{
		{"DOMAIN", valueOrEmpty(existing, parameters.Domain), s.Domain},
		{"MAIL_USER", valueOrEmpty(existing, parameters.MailUser), s.MailUser},
		{"VM_INSTANCE_TYPE", instance.InstanceType, s.VMInstanceType},
		{"VM_BOOT_VOLUME_SIZE", strconv.Itoa(volumeSize), strconv.Itoa(s.VMBootVolumeSize)},
	}
	for _, f := range fixedStackParameters(s) {
		changes = append(changes, settingChange{f.setting, valueOrEmpty(stackParameters, f.parameter), f.value})
	}
	slices.SortStableFunc(changes, func(a, b settingChange) int { return strings.Compare(a.setting, b.setting) })
	var changedSettings []string
	for _, change := range changes {
		if change.deployed != change.wanted {
			changedSettings = append(changedSettings, change.setting+" (deployed "+strconv.Quote(change.deployed)+")")
		}
	}
	if !vmAMIFound {
		changedSettings = append(changedSettings, "VM_AMI_NAME (no VM AMI carries it)")
	}
	if len(changedSettings) > 0 {
		return "settings.json changes " + strings.Join(changedSettings, ", ") +
			", which only a new VM takes. Restore the deployed value, or run ./vm-resources deprovision and then provision (see README)"
	}
	accountID, failure := machine.AccountID()
	if failure != "" {
		return failure
	}
	keyPolicy := kms.Policy(accountID)
	keys := kms.SigningKeys(s)
	// A running VM takes no new key that it holds the public half of, so every such key must exist
	// before the run puts any key policy.
	keyIDs := map[string]string{}
	for _, key := range keys {
		if key.VMHoldsPublicHalf {
			metadata, found, failure := machine.DescribeKey(key.Alias)
			if failure != "" {
				return failure
			}
			if !found {
				return "no KMS key carries " + key.Alias + ". A running VM takes no new key, so a new key takes a reprovision (see README)"
			}
			keyIDs[key.Alias] = metadata.KeyID
		}
	}
	for _, key := range keys {
		// Only the build uses a key whose public half no VM holds, so a running deployment takes a new one.
		if !key.VMHoldsPublicHalf {
			failure = kms.EnsureKey(key, keyPolicy)
			if failure != "" {
				return "apply-settings could not configure the key " + key.Alias + ": " + failure
			}
		} else {
			failure = kms.PutPolicyIfChanged(keyIDs[key.Alias], keyPolicy)
			if failure != "" {
				return failure + ". A running VM takes no new key, so a new key takes a reprovision (see README)"
			}
		}
	}
	failure = env.ensureBuilderKey(accountID)
	if failure != "" {
		return failure
	}
	failure = env.putBuildInstanceAMIIfChanged()
	if failure != "" {
		return failure
	}
	// The VM's network interface and address stay where provision put them.
	subnet, subnetFound := valueOf(stackParameters, "Subnet")
	allocationID, allocationFound := valueOf(stackParameters, "AddressAllocationId")
	if !subnetFound || !allocationFound {
		return "the stack holds no Subnet or AddressAllocationId parameter. Run ./vm-resources provision first (see README)"
	}
	failure = env.deployStack(subnet, allocationID)
	if failure != "" {
		return failure
	}

	address, failure := findAddress()
	if failure != "" {
		return failure
	}
	policy := mtaSTSPolicy(s.Domain, s.MTASTSMode, s.MTASTSMaxAge)
	websiteAliasDomains, mailAliasDomains := aliasDomainValues(s.WebsiteAliasDomains, s.MailAliasDomains)
	dkimSelector, selectorFound := valueOf(existing, parameters.DKIMSelector)
	dkimPublicKey, publicKeyFound := valueOf(existing, parameters.DKIMPublicKey)
	if !selectorFound || !publicKeyFound {
		return "Parameter Store holds no DKIM selector or public key. Run ./vm-resources provision first (see README)"
	}
	names := deploymentNames{
		domain: s.Domain, address: address.PublicIP, dkimSelector: dkimSelector,
		dkimPublicKey: dkimPublicKey, mtaSTSPolicy: policy, websiteAliasDomains: s.WebsiteAliasDomains, mailAliasDomains: s.MailAliasDomains,
		publishesPGPKey: env.publishesPGPKey,
	}
	stored := names
	// The records of a key that the checkout no longer holds are cleared.
	stored.publishesPGPKey = true
	stored.websiteAliasDomains = commands.SplitDomains(valueOrEmpty(existing, parameters.WebsiteAliasDomains))
	stored.mailAliasDomains = commands.SplitDomains(valueOrEmpty(existing, parameters.MailAliasDomains))
	tokenManagementToken, failure := prompt.ReadSecret("deSEC token-management token")
	if failure != "" {
		return failure
	}
	return env.withRunToken("apply-settings", tokenManagementToken, func(runToken desec.RunToken) string {
		written, failure := putIfChanged(path, existing, []machine.KeyValue{
			{Key: parameters.ACMEEmail, Value: s.ACMEEmail},
			{Key: parameters.MTASTSMode, Value: s.MTASTSMode}, {Key: parameters.MTASTSMaxAge, Value: strconv.Itoa(s.MTASTSMaxAge)},
			{Key: parameters.WebsiteAliasDomains, Value: websiteAliasDomains}, {Key: parameters.MailAliasDomains, Value: mailAliasDomains},
		})
		if failure != "" {
			return failure
		}
		if written {
			failure = env.rebootVM(vmInstanceID, nil)
			if failure != "" {
				return failure
			}
		}
		// A sender fetches the MTA-STS policy again when the _mta-sts id changes, so the records follow
		// the boot that serves the new policy.
		rrsets := rrsetsOf(names)
		_, _, failure = writeRRsets(runToken, append(clearedRRsets(rrsetsOf(stored), rrsets), rrsets...))
		return failure
	})
}
