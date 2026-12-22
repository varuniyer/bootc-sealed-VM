package resources

import (
	"commands"
	"strings"
	"vm-resources/desec"
	"vm-resources/kms"
	"vm-resources/machine"
	"vm-resources/parameters"
	"vm-resources/prompt"
	"vm-resources/stack"
	"vm-resources/text"
)

// deprovision removes the deployment once the operator confirms the loss. It keeps the bootc-ip
// address, this repository's and the website's CodeCommit repositories, wireguard-devices, the MX records,
// and mail.<DOMAIN>'s A record. With nothing else of provision's left, it changes nothing.
func (env environment) deprovision() string {
	s := env.settings
	vmPath := s.VMParameterPath
	vmInstanceID, vmFound, failure := findVM()
	if failure != "" {
		return failure
	}
	buildInstances, failure := findInstances(s.BuildInstanceName, []string{"pending", "running", "stopping", "stopped"})
	if failure != "" {
		return failure
	}
	vmAMI, vmAMIFound, failure := findVMAMI(s.VMAMIName)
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
	tunnelName, tunnelNameFound := valueOf(vmValues, parameters.TunnelName)
	domain, deployed := valueOf(vmValues, parameters.Domain)
	if !deployed {
		domain = s.Domain
	}
	if tunnelNameFound {
		failure = checkTunnelName(tunnelName, domain)
		if failure != "" {
			return failure
		}
	}
	// A new VM's secret store starts empty, so only pending preshared keys outlive the deployment,
	// and each other device's hash clears, so that add-device sends it a new key.
	var pending []machine.KeyValue
	pendingValue, pendingFound := valueOf(vmValues, parameters.PendingSecrets)
	if pendingFound {
		secrets, ok := parameters.ParsePendingSecrets(pendingValue)
		if !ok {
			return "pending-secrets is no JSON object of strings"
		}
		for _, secret := range secrets {
			if strings.HasPrefix(secret.Key, commands.PresharedKeyPrefix) {
				pending = append(pending, secret)
			}
		}
	}
	keptPending := ""
	pendingChanged := pendingFound
	if len(pending) > 0 {
		keptPending = parameters.EncodePendingSecrets(pending)
		pendingChanged = keptPending != pendingValue
	}
	keptDevices := ""
	devicesChanged := false
	devicesValue, devicesFound := valueOf(vmValues, parameters.WireguardDevices)
	if devicesFound {
		devices, refusal := parseDevices(devicesValue)
		if refusal != "" {
			return refusal
		}
		for i, device := range devices {
			if _, sent := valueOf(pending, commands.PresharedKeyPrefix+device.Name); !sent {
				devices[i].PresharedKeySHA256 = ""
			}
		}
		keptDevices = renderDevices(devices)
		devicesChanged = keptDevices != devicesValue
	}
	var vmKeys []string
	for _, pair := range vmValues {
		if pair.Key != parameters.WireguardDevices && pair.Key != parameters.PendingSecrets {
			vmKeys = append(vmKeys, pair.Key)
		}
	}
	var buildKeys []string
	for _, pair := range buildValues {
		buildKeys = append(buildKeys, pair.Key)
	}
	var keyAliases []string
	for _, key := range kms.SigningKeys(s) {
		_, keyFound, failure := machine.DescribeKey(key.Alias)
		if failure != "" {
			return failure
		}
		if keyFound {
			keyAliases = append(keyAliases, key.Alias)
		}
	}
	if !vmFound && len(buildInstances) == 0 && !vmAMIFound && !stackFound && len(vmKeys) == 0 && len(buildKeys) == 0 && len(keyAliases) == 0 &&
		!devicesChanged && !pendingChanged {
		machine.Log("Nothing that provision makes exists, so deprovision changes nothing.")
		return ""
	}

	machine.Log("deprovision deletes the VM and everything under its /var: PostgreSQL's data, the WebDAV files, the mail, calendars, and contacts, Stalwart's certificate, and the VM's WireGuard key. It also schedules the deletion of the Secure Boot, PCR, image, and RPM cache keys, so the next provision makes new ones.")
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

	// A build execution ends once its instance launches, so terminating the instances stops each
	// build, which would otherwise register a VM AMI after the deletion.
	instanceIDs := buildInstances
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
	if vmAMIFound {
		failure = machine.DeregisterImage(vmAMI.ID)
		if failure != "" {
			return failure
		}
	}
	// CloudFormation deletes only an empty bucket. The stack's ECR repository sets EmptyOnDelete. The
	// RPM bucket's policy lets the build instances' role alone delete an entry, so the policy goes
	// before the entries.
	described, stackListed, failure := machine.DescribeStack(stack.Name)
	if failure != "" {
		return failure
	}
	if stackListed {
		for _, output := range described.Outputs {
			switch output.Key {
			case "BuildRpmBucket":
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
	names := deploymentNames{domain: s.Domain, tunnelName: tunnelNameOf(s.Domain), dkimSelector: dkimSelector, websiteAliasDomains: s.WebsiteAliasDomains, mailAliasDomains: s.MailAliasDomains}
	if deployed {
		names = deploymentNames{
			domain: domain, tunnelName: tunnelNameOf(domain), dkimSelector: valueOrEmpty(vmValues, parameters.DKIMSelector),
			websiteAliasDomains: commands.SplitDomains(valueOrEmpty(vmValues, parameters.WebsiteAliasDomains)),
			mailAliasDomains:    commands.SplitDomains(valueOrEmpty(vmValues, parameters.MailAliasDomains)),
		}
	}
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
		if devicesChanged {
			failure = parameters.Put(vmPath, parameters.WireguardDevices, keptDevices, false, false)
			if failure != "" {
				return failure
			}
		}
		if pendingChanged {
			// Deleting the parameter removes its earlier versions, which hold the VM's secrets, and
			// Parameter Store asks for 30 seconds before the name is created again. The deletion, the wait,
			// and the write run detached, whatever signal arrives.
			if len(pending) > 0 {
				machine.Log("deprovision is deleting pending-secrets with its earlier versions, and will write the kept device keys once Parameter Store takes the name again.")
			}
			failure = parameters.Delete(vmPath, []string{parameters.PendingSecrets}, true)
			if failure != "" {
				return failure
			}
			if len(pending) > 0 {
				machine.Pause(30, true)
				failure = parameters.Put(vmPath, parameters.PendingSecrets, keptPending, true, true)
				if failure != "" {
					return failure
				}
			}
		}
		failure = parameters.Delete(vmPath, vmKeys, false)
		if failure != "" {
			return failure
		}
		failure = parameters.Delete(s.BuildParameterPath, buildKeys, false)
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
