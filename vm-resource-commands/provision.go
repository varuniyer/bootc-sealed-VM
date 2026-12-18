package resources

import (
	"encoding/hex"
	"slices"
	"vm-resources/certificates"
	"vm-resources/desec"
	"vm-resources/kms"
	"vm-resources/machine"
	"vm-resources/parameters"
	"vm-resources/postgresql"
	"vm-resources/prompt"
	"vm-resources/stack"
	"vm-resources/text"
)

// secretOfParameter pairs each parameter that records a public half, a digest, or a token's ID with
// the pending secret that carries what it describes, in the order of the parameters. The parameter
// describes a gone VM, whose secret store held the secret, when no VM exists and pending-secrets lacks it.
func secretOfParameter() []machine.KeyValue {
	return []machine.KeyValue{
		{Key: parameters.DesecTokenID, Value: parameters.DesecTokenSecret},
		{Key: parameters.DKIMPublicKey, Value: parameters.DKIMKeySecret},
		{Key: parameters.RelayPasswordSHA256, Value: parameters.RelayPasswordSecret},
		{Key: parameters.TunnelCACertificate, Value: parameters.TunnelCAKeySecret},
		{Key: parameters.WebPushPublicKey, Value: parameters.WebPushKeySecret},
		{Key: parameters.WireguardPublicKey, Value: parameters.WireguardKeySecret},
	}
}

// provision creates the deployment and its VM. It runs while no VM exists, and a rerun after a
// stopped run finishes that run. Once the VM has stored its boot secrets, it changes nothing.
func (env environment) provision() string {
	s := env.settings
	path := s.VMParameterPath
	// Each build clones main from this repository's and the website's CodeCommit repositories.
	for _, repository := range []string{s.Repository, s.WebsiteRepository} {
		branchFailure := machine.GetBranch(repository, "main")
		if branchFailure != "" {
			return "the CodeCommit repository " + repository + " has no readable main branch. Run ./vm-resources create-codecommit-repositories and push main first (see README): " + branchFailure
		}
	}
	_, vmFound, failure := findVM()
	if failure != "" {
		return failure
	}
	existing, failure := parameters.FetchAll(path)
	if failure != "" {
		return failure
	}
	if vmFound {
		// Only provision writes the PostgreSQL hash, which the VM's first boot reads.
		if _, found := valueOf(existing, parameters.PostgreSQLExperimentsPasswordHash); found {
			machine.Log("The VM exists, and provision waits until its first boot has stored the boot secrets.")
			return env.removeBootSecretsOnceAccepting()
		}
		machine.Log("The VM exists, so provision changes nothing. Run ./vm-resources apply-settings, change-mail-password, or change-relay-password to change it, or deprovision to remove it (see README).")
		return ""
	}
	// remove-boot-secrets, which ends provision, reaches PostgreSQL through an operator device, which
	// takes an address from 10.0.0.2 to 10.0.0.255, and a new VM admits a device only once it holds
	// the device's preshared key.
	operatorKeyed := false
	if devicesValue, found := valueOf(existing, parameters.WireguardDevices); found {
		devices, failure := parseDevices(devicesValue)
		if failure != "" {
			return failure
		}
		for _, device := range devices {
			if addressInRange(device.Address, firstOperatorDeviceAddress, lastOperatorDeviceAddress) && device.PresharedKeySHA256 != "" {
				operatorKeyed = true
			}
		}
	}
	if !operatorKeyed {
		return "no operator device has a preshared key for a new VM. Run ./vm-resources add-device --operator with a new preshared key first (see README)"
	}
	var pending []machine.KeyValue
	if pendingValue, found := valueOf(existing, parameters.PendingSecrets); found {
		parsed, ok := parameters.ParsePendingSecrets(pendingValue)
		if !ok {
			return "pending-secrets is no JSON object of strings"
		}
		pending = parsed
	}
	for _, pair := range secretOfParameter() {
		_, recorded := valueOf(existing, pair.Key)
		_, sent := valueOf(pending, pair.Value)
		if recorded && !sent {
			return "Parameter Store records " + pair.Key + " of a VM that no longer exists. Run ./vm-resources deprovision first (see README)"
		}
	}
	address, failure := findAddress()
	if failure != "" {
		return failure
	}

	postgresqlPassword, failure := prompt.ReadPassword("PostgreSQL experiments password")
	if failure != "" {
		return failure
	}
	mailPassword, failure := prompt.ReadBcryptPassword("Mail password for " + s.MailUser + "@" + s.Domain)
	if failure != "" {
		return failure
	}
	relayPassword, failure := env.promptRelayPassword()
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
		var secrets []machine.KeyValue
		var values []machine.KeyValue
		tunnelName := tunnelNameOf(s.Domain)
		pendingHash, hashPending := valueOf(pending, parameters.MailPasswordHashSecret)
		mailPasswordHash, hashed, failure := hashMailPasswordUnlessPending(pendingHash, hashPending, mailPassword)
		if failure != "" {
			return failure
		}
		if hashed {
			secrets = append(secrets, machine.KeyValue{Key: parameters.MailPasswordHashSecret, Value: mailPasswordHash})
		}

		accountID, failure := machine.AccountID()
		if failure != "" {
			return failure
		}
		for _, key := range kms.SigningKeys(s) {
			keyFailure := kms.EnsureKey(key, kms.Policy(accountID))
			if keyFailure != "" {
				return "the key " + key.Alias + ": " + keyFailure
			}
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
			failure = parameters.Put(s.BuildParameterPath, parameters.SecurebootCertificate, certificate, false, false)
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

		// Stalwart logs in to Forward Email's relay with this password. The VM cannot show which
		// password it holds, so Parameter Store records the SHA-256 of the one it was sent.
		relayPasswordSHA256 := hex.EncodeToString(machine.SHA256([]byte(relayPassword)))
		values = append(values, machine.KeyValue{Key: parameters.RelayPasswordSHA256, Value: relayPasswordSHA256})
		if valueOrEmpty(existing, parameters.RelayPasswordSHA256) != relayPasswordSHA256 {
			secrets = append(secrets, machine.KeyValue{Key: parameters.RelayPasswordSecret, Value: relayPassword})
		}
		// Push subscriptions name the Web Push key's public half, devices name the WireGuard key's, and
		// DNS publishes the DKIM key's, so each key stays while Parameter Store records its public half.
		dkimPublicKey := ""
		for _, generator := range []struct {
			label     string
			parameter string
			secret    string
			create    func() (string, string, bool)
		}{
			// Each boot issues PostgreSQL its tunnel certificate under this CA, which PostgreSQL clients
			// trust alone for the tunnel name.
			{"tunnel CA", parameters.TunnelCACertificate, parameters.TunnelCAKeySecret, func() (string, string, bool) { return certificates.CreateTunnelCA(s.Repository, tunnelName) }},
			{"Web Push key", parameters.WebPushPublicKey, parameters.WebPushKeySecret, certificates.CreateWebPushKey},
			{"WireGuard key", parameters.WireguardPublicKey, parameters.WireguardKeySecret, certificates.CreateWireguardKey},
			{"DKIM key", parameters.DKIMPublicKey, parameters.DKIMKeySecret, certificates.CreateDKIMKey},
		} {
			publicKey, found := valueOf(existing, generator.parameter)
			if !found {
				key, madePublicKey, made := generator.create()
				if !made {
					return "certificates: the " + generator.label + " could not be made"
				}
				secrets = append(secrets, machine.KeyValue{Key: generator.secret, Value: key})
				publicKey = madePublicKey
			}
			values = append(values, machine.KeyValue{Key: generator.parameter, Value: publicKey})
			if generator.parameter == parameters.DKIMPublicKey {
				dkimPublicKey = publicKey
			}
		}

		policy := mtaSTSPolicy(s.Domain, s.MTASTSMode, s.MTASTSMaxAge)
		values = append(values, machine.KeyValue{Key: parameters.MTASTSPolicy, Value: policy})
		values = append(values, machine.KeyValue{Key: parameters.DKIMSelector, Value: dkimSelector})
		// A new VM's Stalwart generates a new key, so the run deletes the TLSA record that pinned the
		// old one, and publish-tlsa pins the new one.
		rrsets := rrsetsOf(deploymentNames{
			domain: s.Domain, tunnelName: tunnelName, address: address.PublicIP, dkimSelector: dkimSelector, dkimPublicKey: dkimPublicKey,
			mtaSTSPolicy: policy, websiteAliasDomains: s.WebsiteAliasDomains, mailAliasDomains: s.MailAliasDomains,
		})
		rrsets = append(rrsets, plannedRRset{name: tlsaNameOf(s.Domain), Type: "TLSA", records: []string{}})
		zoneNames, failure := writeRRsets(runToken, rrsets)
		if failure != "" {
			return failure
		}
		// Stalwart writes its DNS-01 challenges through the VM's deSEC token, whose policies deny every
		// RRset but the two _acme-challenge TXT sets, and which deSEC accepts from the VM's address alone.
		zone, failure := desec.ZoneOf(zoneNames, s.Domain)
		if failure != "" {
			return failure
		}
		scope := desec.WriterScope(zone, address.PublicIP+"/32", desec.Subname("_acme-challenge."+mailNameOf(s.Domain), zone), desec.Subname("_acme-challenge."+tunnelName, zone))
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
			machine.KeyValue{Key: parameters.TunnelName, Value: tunnelName}, machine.KeyValue{Key: parameters.MailUser, Value: s.MailUser},
			machine.KeyValue{Key: parameters.WebsiteAliasDomains, Value: websiteAliasDomains}, machine.KeyValue{Key: parameters.MailAliasDomains, Value: mailAliasDomains})
		slices.SortStableFunc(values, machine.CompareKeys)
		for _, value := range values {
			if value.Value != valueOrEmpty(existing, value.Key) {
				failure = parameters.Put(path, value.Key, value.Value, false, false)
				if failure != "" {
					return failure
				}
			}
		}
		// Only the first boot reads the PostgreSQL hash, which SCRAM salts.
		storedVerifier, verifierFound := valueOf(existing, parameters.PostgreSQLExperimentsPasswordHash)
		if !verifierFound || !postgresql.SCRAMVerifies(postgresqlPassword, storedVerifier) {
			verifier, failure := postgresql.NewSCRAMVerifier(postgresqlPassword)
			if failure != "" {
				return failure
			}
			failure = parameters.Put(path, parameters.PostgreSQLExperimentsPasswordHash, verifier, true, false)
			if failure != "" {
				return failure
			}
		}
		// The VM takes its firmware keys from the VM AMI. The role lets the VM read its parameters and
		// pull its image, and a hop limit of 1 keeps the role's credentials from anything behind a NAT.
		networkInterface, failure := stack.FetchOutputValue("VmInterface")
		if failure != "" {
			return failure
		}
		placementGroup, failure := stack.FetchOutputValue("VmPlacementGroup")
		if failure != "" {
			return failure
		}
		failure = machine.RunInstance(machine.LaunchSpec{
			ImageID: vmAMI.ID, InstanceType: s.VMInstanceType, NetworkInterfaceID: networkInterface, PlacementGroup: placementGroup, InstanceProfile: vmName,
			RootDeviceName: "/dev/sda1", VolumeType: "gp3", NameTag: vmName, VolumeSize: s.VMBootVolumeSize, HopLimit: 1,
		})
		if failure != "" {
			return failure
		}
		return env.removeBootSecretsOnceAccepting()
	})
}
