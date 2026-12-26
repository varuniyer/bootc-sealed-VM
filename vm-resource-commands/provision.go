package resources

import (
	"slices"
	"strconv"
	"vm-resources/certificates"
	"vm-resources/desec"
	"vm-resources/kms"
	"vm-resources/machine"
	"vm-resources/parameters"
	"vm-resources/prompt"
	"vm-resources/stack"
	"vm-resources/text"
)

// provision creates the deployment and its VM. It runs while no VM exists, and a rerun after a
// stopped run finishes that run. Once the VM has stored its boot secrets, it changes nothing.
func (env environment) provision() string {
	s := env.settings
	path := s.VMParameterPath
	// A build stops at its clone of a missing main, so provision checks each before it asks for a secret.
	for _, repository := range s.CodeCommitRepositories() {
		branchFailure := machine.GetBranch(repository, "main")
		if branchFailure != "" {
			return "the CodeCommit repository " + repository + " has no readable main branch. Run ./vm-resources create-codecommit-repositories and push main first (see README): " + branchFailure
		}
	}
	vmInstanceID, vmFound, failure := findVM()
	if failure != "" {
		return failure
	}
	existing, failure := parameters.FetchAll(path)
	if failure != "" {
		return failure
	}
	var pending []machine.KeyValue
	if pendingValue, found := valueOf(existing, parameters.PendingSecrets); found {
		parsed, ok := parameters.ParsePendingSecrets(pendingValue)
		if !ok {
			return "pending-secrets is no JSON object of strings"
		}
		pending = parsed
	}
	if vmFound {
		// Only provision sends the Tailscale auth key, which the VM's first boot reads.
		bootRequest, requested := valueOf(pending, parameters.BootRequestSecret)
		if _, authKeyPending := valueOf(pending, parameters.TailscaleAuthKeySecret); authKeyPending && requested {
			machine.Log("The VM exists, and provision waits until its first boot has stored the boot secrets.")
			return env.removeBootSecretsOnceStored(vmInstanceID, bootRequest)
		}
		machine.Log("The VM exists, so provision changes nothing. Run ./vm-resources apply-settings, change-mail-password, or change-relay-password to change it, or deprovision to remove it (see README).")
		return ""
	}
	// Each build tests its release before publishing it, and a build whose test lacks either of these publishes nothing.
	if s.ReleaseTestDomain == nil {
		return "settings.json must set RELEASE_TEST_DOMAIN, which the release test takes. Set it, commit, and push main (see README)"
	}
	for _, key := range []struct{ parameter, command string }{
		{s.ReleaseTestTailscaleKeyParameter, "set-release-test-tailscale-key"},
		{s.ReleaseTestEphemeralTailscaleKeyParameter, "set-release-test-ephemeral-tailscale-key"},
	} {
		_, keyStored, failure := parameters.Fetch(s.BuildParameterPath, key.parameter)
		if failure != "" {
			return failure
		}
		if !keyStored {
			return "one of the release test's Tailscale auth keys is missing. Run ./vm-resources " + key.command + " first (see README)"
		}
	}
	secretParameters := []struct {
		parameter string
		secret    string
		label     string
		create    func() (string, string, bool)
	}{
		{parameters.DesecTokenID, parameters.DesecTokenSecret, "", nil},
		{parameters.DKIMPublicKey, parameters.DKIMKeySecret, "DKIM key", certificates.CreateDKIMKey},
		{parameters.RelayUsername, parameters.RelayPasswordSecret, "", nil},
	}
	for _, pair := range secretParameters {
		_, recorded := valueOf(existing, pair.parameter)
		_, sent := valueOf(pending, pair.secret)
		if recorded && !sent {
			return "Parameter Store records " + pair.parameter + " of a VM that no longer exists. Run ./vm-resources deprovision first (see README)"
		}
	}
	address, failure := findAddress()
	if failure != "" {
		return failure
	}
	accountID, failure := machine.AccountID()
	if failure != "" {
		return failure
	}
	for _, key := range kms.SigningKeys(s) {
		keyFailure := kms.EnsureKey(key, kms.Policy(accountID))
		if keyFailure != "" {
			return "provision could not configure the key " + key.Alias + ": " + keyFailure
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
	// The stack puts the VM's network interface in the default subnet of the first zone, by name,
	// that offers VM_INSTANCE_TYPE.
	zones, failure := machine.DescribeInstanceTypeZones(s.VMInstanceType)
	if failure != "" {
		return failure
	}
	subnets, failure := machine.DescribeDefaultSubnets(zones)
	if failure != "" {
		return failure
	}
	if len(zones) == 0 || len(subnets) == 0 {
		return "no zone with a default subnet offers " + s.VMInstanceType
	}
	subnet := subnets[0]
	for i := 1; i < len(subnets); i++ {
		if subnets[i].Zone < subnet.Zone {
			subnet = subnets[i]
		}
	}
	failure = env.deployStack(subnet.ID, address.AllocationID)
	if failure != "" {
		return failure
	}
	// The build needs a builder, which a publisher instance publishes with the key and bucket made above.
	_, published, failure := parameters.Fetch(s.BuildParameterPath, s.BuilderDigestParameter)
	if failure != "" {
		return failure
	}
	if !published {
		publishers, failure := findInstances(s.PublisherInstanceName, []string{"pending", "running"})
		if failure != "" {
			return failure
		}
		if len(publishers) == 0 {
			stateMachine, failure := stack.FetchOutputValue("PublisherStateMachineArn")
			if failure != "" {
				return failure
			}
			if _, failure := machine.StartExecution(stateMachine); failure != "" {
				return failure
			}
		}
		return "a publisher instance is publishing the first builder. Run provision again once Parameter Store holds " +
			s.BuildParameterPath + s.BuilderDigestParameter + " (see README)"
	}

	mailPassword, failure := prompt.ReadPassword("Mail password for " + s.MailUser + "@" + s.Domain)
	if failure != "" {
		return failure
	}
	gologdbPassword, failure := prompt.ReadPassword("gologdb administrative password")
	if failure != "" {
		return failure
	}
	authKey, failure := prompt.ReadSecret("Tailscale one-time auth key")
	if failure != "" {
		return failure
	}
	tokenManagementToken, failure := prompt.ReadSecret("deSEC token-management token")
	if failure != "" {
		return failure
	}
	return env.withRunToken("provision", tokenManagementToken, func(runToken desec.RunToken) string {
		// secrets holds what this run adds to the pending secrets, which every boot stores in the
		// secret store, and values holds the VM parameters the run writes.
		request, failure := newBootRequest()
		if failure != "" {
			return failure
		}
		secrets := []machine.KeyValue{request, {Key: parameters.TailscaleAuthKeySecret, Value: authKey}}
		for _, key := range mailPasswordHashSecrets {
			secrets, failure = addPasswordHash(secrets, pending, key, mailPassword)
			if failure != "" {
				return failure
			}
		}
		secrets, failure = addPasswordHash(secrets, pending, parameters.GologdbPasswordHashSecret, gologdbPassword)
		if failure != "" {
			return failure
		}
		var values []machine.KeyValue

		// The firmware matches the Secure Boot certificate itself, so a VM AMI built under an earlier
		// certificate would give a new VM firmware that rejects the new signatures. A VM AMI neither
		// available nor pending, such as a failed one, would leave the wait below with no build to see.
		_, certificateListed, failure := parameters.Fetch(s.BuildParameterPath, parameters.SecurebootCertificate)
		if failure != "" {
			return failure
		}
		vmAMI, vmAMIFound, failure := findVMAMI(s.VMAMIName)
		if failure != "" {
			return failure
		}
		if vmAMIFound && (!certificateListed || (vmAMI.State != "available" && vmAMI.State != "pending")) {
			failure = machine.DeregisterImage(vmAMI.ID)
			if failure != "" {
				return failure
			}
			vmAMI = machine.Image{}
			vmAMIFound = false
		}
		if !certificateListed {
			publicKey, failure := machine.GetPublicKey(s.SecurebootKey)
			if failure != "" {
				return failure
			}
			certificate, made := certificates.CreateSecurebootCertificate(s.Repository, publicKey)
			if !made {
				return "certificates: the Secure Boot certificate could not be made"
			}
			failure = parameters.Put(s.BuildParameterPath, parameters.SecurebootCertificate, certificate, false)
			if failure != "" {
				return failure
			}
		}
		// A newer build ends an older one, which may have fetched an earlier certificate.
		buildInstances, failure := findInstances(s.BuildInstanceName, []string{"pending", "running"})
		if failure != "" {
			return failure
		}
		executionARN, executionUnchecked := "", false
		var earlierBuildInstances []string
		if !vmAMIFound && (!certificateListed || len(buildInstances) == 0) {
			earlierBuildInstances = buildInstances
			stateMachine, failure := stack.FetchOutputValue("BuildStateMachineArn")
			if failure != "" {
				return failure
			}
			executionARN, failure = machine.StartExecution(stateMachine)
			if failure != "" {
				return failure
			}
			executionUnchecked = true
			machine.Log("provision started a build and is waiting for its VM AMI.")
		}
		// When this run starts an execution, only an instance that appears after the start shows the new
		// build.
		buildVisible := func() bool {
			return vmAMI.State == "pending" || slices.ContainsFunc(buildInstances, func(id string) bool {
				return !slices.Contains(earlierBuildInstances, id)
			})
		}
		seen := buildVisible()
		for vmAMI.State != "available" {
			if !machine.Pause(text.PollSeconds, false) {
				return text.Interrupted
			}
			vmAMI, vmAMIFound, failure = findVMAMI(s.VMAMIName)
			if failure != "" {
				return failure
			}
			buildInstances, failure = findInstances(s.BuildInstanceName, []string{"pending", "running"})
			if failure != "" {
				return failure
			}
			if !seen && len(buildInstances) == 0 && !vmAMIFound && executionUnchecked {
				status, visible, failure := machine.DescribeExecution(executionARN)
				if failure != "" {
					return failure
				}
				if visible {
					switch status {
					case "FAILED", "TIMED_OUT", "ABORTED":
						return "the build execution " + executionARN + " ended with status " + status + " before a build instance or VM AMI appeared"
					case "SUCCEEDED":
						executionUnchecked = false
					}
				}
			}
			if seen && len(buildInstances) == 0 && vmAMI.State != "pending" && vmAMI.State != "available" {
				logBucket, failure := stack.FetchOutputValue(buildLogBucketOutput)
				if failure != "" {
					return failure
				}
				return "the build ended without an available VM AMI. Read its log in s3://" + logBucket + "/" + s.BuildLog
			}
			seen = seen || buildVisible()
		}

		// solomail logs in to SES's SMTP interface with an access key's ID and the password derived from
		// its secret. Parameter Store records the ID, and a run keeps the key while it does.
		relayUsername, relayRecorded := valueOf(existing, parameters.RelayUsername)
		if !relayRecorded {
			var relayPassword string
			relayUsername, relayPassword, failure = env.newRelayLogin()
			if failure != "" {
				return failure
			}
			secrets = append(secrets, machine.KeyValue{Key: parameters.RelayPasswordSecret, Value: relayPassword})
		}
		values = append(values, machine.KeyValue{Key: parameters.RelayUsername, Value: relayUsername},
			machine.KeyValue{Key: parameters.RelayHost, Value: "email-smtp." + machine.Region() + ".amazonaws.com"})
		// Parameter Store retains the public half that DNS publishes, so provision reuses its key.
		dkimPublicKey := ""
		for _, pair := range secretParameters {
			if pair.create == nil {
				continue
			}
			publicKey, found := valueOf(existing, pair.parameter)
			if !found {
				key, madePublicKey, made := pair.create()
				if !made {
					return "certificates: the " + pair.label + " could not be made"
				}
				secrets = append(secrets, machine.KeyValue{Key: pair.secret, Value: key})
				publicKey = madePublicKey
			}
			values = append(values, machine.KeyValue{Key: pair.parameter, Value: publicKey})
			if pair.parameter == parameters.DKIMPublicKey {
				dkimPublicKey = publicKey
			}
		}

		policy := mtaSTSPolicy(s.Domain, s.MTASTSMode, s.MTASTSMaxAge)
		values = append(values, machine.KeyValue{Key: parameters.MTASTSMode, Value: s.MTASTSMode},
			machine.KeyValue{Key: parameters.MTASTSMaxAge, Value: strconv.Itoa(s.MTASTSMaxAge)},
			machine.KeyValue{Key: parameters.DKIMSelector, Value: dkimSelector})
		// A new VM's solomail makes a new certificate key, and it waits out a TLSA record of another
		// key, so the run deletes the old record.
		rrsets := rrsetsOf(deploymentNames{
			domain: s.Domain, address: address.PublicIP, dkimSelector: dkimSelector, dkimPublicKey: dkimPublicKey,
			mtaSTSPolicy: policy, websiteAliasDomains: s.WebsiteAliasDomains, mailAliasDomains: s.MailAliasDomains,
			publishesPGPKey: env.publishesPGPKey,
		})
		rrsets = append(rrsets, plannedRRset{name: tlsaNameOf(s.Domain), Type: "TLSA", records: []string{}})
		zoneNames, _, failure := writeRRsets(runToken, rrsets)
		if failure != "" {
			return failure
		}
		// solomail writes its DNS-01 challenges and TLSA record through the VM's deSEC token, whose policies
		// deny every other RRset, and which deSEC accepts from the VM's address alone.
		zone, failure := desec.ZoneOf(zoneNames, s.Domain)
		if failure != "" {
			return failure
		}
		scope := desec.WriterScope(zone, address.PublicIP+"/32",
			desec.RRset{Subname: desec.Subname("_acme-challenge."+mailNameOf(s.Domain), zone), Type: "TXT"},
			desec.RRset{Subname: desec.Subname(tlsaNameOf(s.Domain), zone), Type: "TLSA"})
		tokenID, tokenRecorded := valueOf(existing, parameters.DesecTokenID)
		tokenCurrent := false
		if tokenRecorded {
			tokenScope, tokenFound, failure := desec.FetchTokenScope(env.desecAPI, tokenManagementToken, tokenID)
			if failure != "" {
				return failure
			}
			tokenCurrent = tokenFound && tokenScope.Equal(scope)
		}
		if !tokenCurrent {
			createdID, tokenSecret, failure := desec.CreateScopedToken(env.desecAPI, tokenManagementToken, vmDesecTokenName, scope)
			if failure != "" {
				return failure
			}
			tokenID = createdID
			secrets = append(secrets, machine.KeyValue{Key: parameters.DesecTokenSecret, Value: tokenSecret})
		}
		values = append(values, machine.KeyValue{Key: parameters.DesecTokenID, Value: tokenID})

		// The pending secrets go first, so every parameter that records a public half or a digest names
		// a pending secret, which the check of a gone VM above relies on.
		_, failure = parameters.AddPendingSecrets(path, secrets)
		if failure != "" {
			return failure
		}
		websiteAliasDomains, mailAliasDomains := aliasDomainValues(s.WebsiteAliasDomains, s.MailAliasDomains)
		values = append(values, machine.KeyValue{Key: parameters.ACMEEmail, Value: s.ACMEEmail}, machine.KeyValue{Key: parameters.Domain, Value: s.Domain},
			machine.KeyValue{Key: parameters.MailUser, Value: s.MailUser},
			machine.KeyValue{Key: parameters.WebsiteAliasDomains, Value: websiteAliasDomains}, machine.KeyValue{Key: parameters.MailAliasDomains, Value: mailAliasDomains})
		if _, failure := putIfChanged(path, existing, values); failure != "" {
			return failure
		}
		// The VM takes its firmware keys from the VM AMI. The role lets the VM read its parameters and
		// the releases, and a hop limit of 1 keeps the role's credentials from anything behind a NAT.
		networkInterface, failure := stack.FetchOutputValue("VmInterface")
		if failure != "" {
			return failure
		}
		placementGroup, failure := stack.FetchOutputValue("VmPlacementGroup")
		if failure != "" {
			return failure
		}
		vmInstanceID, failure = machine.RunInstance(machine.LaunchSpec{
			ImageID: vmAMI.ID, InstanceType: s.VMInstanceType, NetworkInterfaceID: networkInterface, PlacementGroup: placementGroup, InstanceProfile: vmName,
			RootDeviceName: "/dev/sda1", VolumeType: "gp3", NameTag: vmName, VolumeSize: s.VMBootVolumeSize, HopLimit: 1,
		})
		if failure != "" {
			return failure
		}
		return env.removeBootSecretsOnceStored(vmInstanceID, request.Value)
	})
}
