package resources

import (
	"commands"
	"vm-resources/desec"
	"vm-resources/kms"
	"vm-resources/machine"
	"vm-resources/parameters"
	"vm-resources/prompt"
	"vm-resources/stack"
	"vm-resources/text"
)

// deprovision removes the deployment once the operator confirms the loss. It keeps the sealed-go-linux-ip
// address, the CodeCommit repositories that builds clone, the MX records, and mail.<DOMAIN>'s A record. With nothing else of provision's left, it changes nothing.
func (env environment) deprovision() string {
	s := env.settings
	vmPath := s.VMParameterPath
	vmInstanceID, vmFound, failure := findVM()
	if failure != "" {
		return failure
	}
	// A test instance holds the build security group, and the release test's VM holds its own, which the stack's
	// deletion removes.
	var buildAndTestInstancesAndReleaseTestVM []string
	for _, name := range []string{s.BuildInstanceName, s.TestInstanceName, commands.ReleaseTestName} {
		ids, failure := findInstances(name, unterminated)
		if failure != "" {
			return failure
		}
		buildAndTestInstancesAndReleaseTestVM = append(buildAndTestInstancesAndReleaseTestVM, ids...)
	}
	// A build that stopped during its release test left the candidate AMI registered.
	var vmAMIs []machine.Image
	for _, name := range []string{s.VMAMIName, s.VMAMIName + commands.CandidateAMISuffix} {
		image, found, failure := findVMAMI(name)
		if failure != "" {
			return failure
		}
		if found {
			vmAMIs = append(vmAMIs, image)
		}
	}
	// A build that stopped during its downgrade test left a snapshot, a detached volume, or both.
	snapshotIDs, failure := machine.DescribeSnapshotIDs(commands.SnapshotOwner, commands.SnapshotFilters)
	if failure != "" {
		return failure
	}
	volumeIDs, failure := machine.DescribeVolumeIDs(commands.DetachedVolumeFilters)
	if failure != "" {
		return failure
	}
	stackFound, failure := stack.Present()
	if failure != "" {
		return failure
	}
	vmValues, failure := parameters.FetchAll(vmPath)
	if failure != "" {
		return failure
	}
	buildValues, failure := parameters.FetchAll(s.BuildParameterPath)
	if failure != "" {
		return failure
	}
	releaseTestValues, failure := parameters.FetchAll(commands.ReleaseTestPath)
	if failure != "" {
		return failure
	}
	domain, deployed := valueOf(vmValues, parameters.Domain)
	if !deployed {
		domain = s.Domain
	}
	var vmKeys []string
	for _, pair := range vmValues {
		vmKeys = append(vmKeys, pair.Key)
	}
	var buildKeys []string
	for _, pair := range buildValues {
		buildKeys = append(buildKeys, pair.Key)
	}
	var releaseTestKeys []string
	for _, pair := range releaseTestValues {
		releaseTestKeys = append(releaseTestKeys, pair.Key)
	}
	var keyAliases []string
	for _, key := range append(kms.SigningKeys(s), kms.BuilderKey(s)) {
		_, keyFound, failure := machine.DescribeKey(key.Alias)
		if failure != "" {
			return failure
		}
		if keyFound {
			keyAliases = append(keyAliases, key.Alias)
		}
	}
	if !vmFound && len(buildAndTestInstancesAndReleaseTestVM) == 0 && len(vmAMIs) == 0 && len(snapshotIDs) == 0 && len(volumeIDs) == 0 && !stackFound && len(vmKeys) == 0 && len(buildKeys) == 0 && len(releaseTestKeys) == 0 && len(keyAliases) == 0 {
		machine.Log("Nothing that provision makes exists, so deprovision changes nothing.")
		return ""
	}

	machine.Log("deprovision deletes the VM and everything under its /var: gologdb's data, the mail, calendars, and contacts, solomail's certificate, and the VM's Tailscale state. Delete the VM's node in the Tailscale admin console yourself, so a new VM can take its name. It also schedules the deletion of the Secure Boot, PCR, image, RPM cache, and builder keys, so the next provision makes new ones.")
	confirmation, failure := prompt.ReadLine("Type " + s.Repository + " to delete all of it")
	if failure != "" {
		return failure
	}
	if confirmation != s.Repository {
		return "the confirmation differs, so deprovision changed nothing"
	}
	tokenManagementToken, failure := prompt.ReadSecret("deSEC token-management token")
	if failure != "" {
		return failure
	}

	// A run of the build state machine launches both instances at its start, so terminating them stops each build,
	// which would otherwise register a VM AMI after the deletion. The run then ends within its five-minute wait.
	instanceIDs := buildAndTestInstancesAndReleaseTestVM
	if vmFound {
		instanceIDs = append(instanceIDs, vmInstanceID)
	}
	if len(instanceIDs) > 0 {
		failure = machine.TerminateInstances(instanceIDs)
		if failure != "" {
			return failure
		}
		machine.Log("deprovision is terminating the VM and the build instances and waiting until they end.")
		// The wait ends when every instance is terminated and fails once one is pending or stopping,
		// as the AWS SDK's InstanceTerminated waiter does, or after an hour.
		deadline := machine.Now() + 3600
		for {
			instances, failure := machine.DescribeInstances(instanceIDs)
			if failure != "" {
				return failure
			}
			terminated := len(instances) > 0
			for _, instance := range instances {
				if instance.State == "pending" || instance.State == "stopping" {
					return "the instance " + instance.ID + " is " + instance.State + " while deprovision waits until it is terminated"
				}
				if instance.State != "terminated" {
					terminated = false
				}
			}
			if terminated {
				break
			}
			if machine.Now()+text.PollSeconds > deadline {
				return "the VM and the build instances are not terminated an hour after deprovision terminated them"
			}
			if !machine.Pause(text.PollSeconds, false) {
				return text.Interrupted
			}
		}
	}
	for _, image := range vmAMIs {
		failure = machine.DeregisterImage(image.ID)
		if failure != "" {
			return failure
		}
	}
	for _, id := range snapshotIDs {
		failure = machine.DeleteSnapshot(id)
		if failure != "" {
			return failure
		}
	}
	// The termination of the release test's VM can leave its volume detached, so the volumes are listed again.
	volumeIDs, failure = machine.DescribeVolumeIDs(commands.DetachedVolumeFilters)
	if failure != "" {
		return failure
	}
	for _, id := range volumeIDs {
		failure = machine.DeleteVolume(id)
		if failure != "" {
			return failure
		}
	}
	// CloudFormation deletes only an empty bucket.
	described, stackListed, failure := machine.DescribeStack(stack.Name)
	if failure != "" {
		return failure
	}
	if stackListed {
		for _, output := range described.Outputs {
			switch output.Key {
			case "BuildRpmBucket", "BuilderBucket", "ReleaseBucket", "ReleaseTestBucket":
				failure = machine.DeleteBucketPolicy(output.Value)
				if failure != "" {
					return failure
				}
			case buildLogBucketOutput:
			default:
				continue
			}
			bucket := output.Value
			nextToken := ""
			for {
				page, bucketFound, failure := machine.ListObjects(bucket, nextToken)
				if failure != "" {
					return failure
				}
				if !bucketFound {
					break
				}
				if len(page.Keys) > 0 {
					failure = machine.DeleteObjects(bucket, page.Keys)
					if failure != "" {
						return failure
					}
				}
				if page.NextToken == nil {
					break
				}
				nextToken = *page.NextToken
			}
		}
	}
	machine.Log("deprovision is deleting the stack and waiting until CloudFormation finishes.")
	failure = stack.Remove()
	if failure != "" {
		return failure
	}

	// The DNS records derive from the deployment's parameters, which the step after this deletes,
	// and from settings.json while a stopped provision left none. The MX and mail A RRsets stay, so
	// mail sent before the next provision arrives once its VM runs, since senders retry for days.
	names := deploymentNames{domain: s.Domain, dkimSelector: dkimSelector, websiteAliasDomains: s.WebsiteAliasDomains, mailAliasDomains: s.MailAliasDomains}
	if deployed {
		names = deploymentNames{
			domain: domain, dkimSelector: valueOrEmpty(vmValues, parameters.DKIMSelector),
			websiteAliasDomains: commands.SplitDomains(valueOrEmpty(vmValues, parameters.WebsiteAliasDomains)),
			mailAliasDomains:    commands.SplitDomains(valueOrEmpty(vmValues, parameters.MailAliasDomains)),
		}
	}
	// The checkout may have lost the public key since its records were written.
	names.publishesPGPKey = true
	deleted := []plannedRRset{{name: tlsaNameOf(names.domain), Type: "TLSA"}}
	for _, rrset := range rrsetsOf(names) {
		if rrset.Type != "MX" && (rrset.name != mailNameOf(names.domain) || rrset.Type != "A") {
			deleted = append(deleted, rrset)
		}
	}
	return env.withRunToken("deprovision", tokenManagementToken, func(runToken desec.RunToken) string {
		_, _, failure = writeRRsets(runToken, clearedRRsets(deleted, nil))
		if failure != "" {
			return failure
		}
		failure = desec.DeleteTokensNamed(env.desecAPI, tokenManagementToken, vmDesecTokenName)
		if failure != "" {
			return failure
		}
		failure = machine.DeleteSMTPUser(smtpUserName)
		if failure != "" {
			return failure
		}
		failure = parameters.Delete(vmPath, vmKeys)
		if failure != "" {
			return failure
		}
		failure = parameters.Delete(s.BuildParameterPath, buildKeys)
		if failure != "" {
			return failure
		}
		failure = parameters.Delete(commands.ReleaseTestPath, releaseTestKeys)
		if failure != "" {
			return failure
		}
		for _, alias := range keyAliases {
			failure = kms.ScheduleKeyDeletionUnlessPending(alias)
			if failure != "" {
				return failure
			}
		}
		return ""
	})
}
