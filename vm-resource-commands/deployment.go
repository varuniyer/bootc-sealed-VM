package resources

import (
	"strconv"
	"vm-resources/desec"
	"vm-resources/machine"
	"vm-resources/parameters"
	"vm-resources/settings"
	"vm-resources/text"
)

const (
	vmName = "bootc-vm"
	// DKIM records live at <selector>._domainkey.<DOMAIN>.
	dkimSelector = "mail"
	// addressName tags the VM's Elastic IP address, which provision and apply-settings find by it.
	addressName = "bootc-ip"
	// vmDesecTokenName names the deSEC token that Stalwart writes its DNS-01 challenges through.
	vmDesecTokenName = "stalwart"
)

// environment holds what the commands that change the deployment take from settings.json, and the
// address of deSEC's API, which a test replaces. Every call outside the program goes through
// machine, whose test hooks replace AWS, the terminal, and the VM's servers.
type environment struct {
	settings settings.Settings
	desecAPI string
}

func loadEnvironment() (environment, string) {
	deploymentSettings, failure := loadSettingsAndAWS()
	return environment{settings: deploymentSettings, desecAPI: "https://desec.io/api/v1"}, failure
}

// withRunToken returns the failures of run and of the token's deletion, which happens even when
// run fails.
func (env environment) withRunToken(name, tokenManagementToken string, run func(desec.RunToken) string) (failure string) {
	runToken, failure := desec.CreateRunToken(env.desecAPI, tokenManagementToken, name)
	if failure != "" {
		return failure
	}
	defer func() { failure = text.JoinFailures(failure, runToken.Delete()) }()
	return run(runToken)
}

// findInstances returns the IDs of the instances whose Name tag is name, in states.
func findInstances(name string, states []string) ([]string, string) {
	var ids []string
	nextToken := ""
	for {
		page, next, failure := machine.DescribeInstancesNamed(name, states, nextToken)
		if failure != "" {
			return ids, failure
		}
		for i := 0; i < len(page); i++ {
			ids = append(ids, page[i])
		}
		if next == "" {
			return ids, ""
		}
		nextToken = next
	}
}

// findVM returns the VM's instance ID, and false while no VM exists.
func findVM() (string, bool, string) {
	ids, failure := findInstances(vmName, []string{"pending", "running", "stopping", "stopped"})
	if failure != "" || len(ids) == 0 {
		return "", false, failure
	}
	if len(ids) > 1 {
		return "", false, strconv.Itoa(len(ids)) + " instances are named " + vmName
	}
	return ids[0], true, ""
}

// requireVM returns the VM's instance ID, and fails while no VM exists.
func (env environment) requireVM() (string, string) {
	vmInstanceID, found, failure := findVM()
	if failure == "" && !found {
		failure = "no VM exists. Run ./vm-resources provision first (see README)"
	}
	return vmInstanceID, failure
}

// findVMAMI returns the VM AMI that the build registered under name, and false while none exists.
func findVMAMI(name string) (machine.Image, bool, string) {
	images, failure := machine.DescribeImages("self", name)
	if failure != "" || len(images) == 0 {
		return machine.Image{}, false, failure
	}
	return images[0], true, ""
}

// findAddress returns the bootc-ip address, which reserve-address allocates.
func findAddress() (machine.Address, string) {
	addresses, failure := machine.DescribeAddressesNamed(addressName)
	if failure != "" {
		return machine.Address{}, failure
	}
	if len(addresses) == 0 {
		return machine.Address{}, "no Elastic IP address is named " + addressName + ". Run ./vm-resources reserve-address first (see README)"
	}
	if len(addresses) > 1 {
		return machine.Address{}, strconv.Itoa(len(addresses)) + " Elastic IP addresses are named " + addressName + ", and the deployment takes one"
	}
	return addresses[0], ""
}

// checkTunnelName fails when stored, the tunnel-name parameter, differs from the name that
// tunnelNameOf gives domain. The commands connect to that name and send it a typed password, so no
// other writer of the parameter may choose it.
func checkTunnelName(stored string, domain string) string {
	derived := tunnelNameOf(domain)
	if stored != derived {
		return "the " + parameters.TunnelName + " parameter holds " + strconv.Quote(stored) + ", and provision writes " + strconv.Quote(derived) +
			" for the domain " + domain + ". The command stops before it uses a name that provision did not write"
	}
	return ""
}

// fetchTunnelName returns the tunnel-name parameter, and fails while Parameter Store lacks it or
// checkTunnelName refuses it. A command that reboots the VM calls it before it prompts or writes.
func (env environment) fetchTunnelName() (string, string) {
	tunnelName, found, failure := parameters.Fetch(env.settings.VMParameterPath, parameters.TunnelName)
	if failure != "" {
		return "", failure
	}
	if !found {
		return "", "Parameter Store holds no tunnel-name. Run ./vm-resources provision first (see README)"
	}
	return tunnelName, checkTunnelName(tunnelName, env.settings.Domain)
}

// fetchTunnelNameAndRoots returns the name under which PostgreSQL answers on the tunnel and the
// tunnel CA's certificate, which alone verifies PostgreSQL's certificate.
func (env environment) fetchTunnelNameAndRoots() (string, string, string) {
	path := env.settings.VMParameterPath
	tunnelName, foundName, failure := parameters.Fetch(path, parameters.TunnelName)
	if failure != "" {
		return "", "", failure
	}
	rootsPEM, foundCertificate, failure := parameters.Fetch(path, parameters.TunnelCACertificate)
	if failure != "" {
		return "", "", failure
	}
	if !foundName || !foundCertificate || !machine.ParsesAsCertificates(rootsPEM) {
		return "", "", "Parameter Store holds no tunnel-name or tunnel-ca-certificate. Run ./vm-resources provision first (see README)"
	}
	return tunnelName, rootsPEM, checkTunnelName(tunnelName, env.settings.Domain)
}

// waitForPostgreSQL returns the public key of the first answer of PostgreSQL at tunnelName from a
// server that accepts connections when accepting is set, under another key than previousKey when
// hasPrevious is set. An attempt without an answer tells nothing, so it waits on.
func waitForPostgreSQL(tunnelName string, rootsPEM string, accepting bool, previousKey []byte, hasPrevious bool) ([]byte, string) {
	for {
		publicKey, answered, isAccepting, failure := machine.PostgreSQLAnswer(tunnelName, "5432", rootsPEM)
		if failure != "" {
			return publicKey, failure
		}
		if answered && (isAccepting || !accepting) && (!hasPrevious || string(publicKey) != string(previousKey)) {
			return publicKey, ""
		}
		if !machine.Pause(text.PollSeconds, false) {
			return publicKey, text.Interrupted
		}
	}
}

func bootSecretNames() []string {
	return []string{parameters.PendingSecrets, parameters.PostgreSQLExperimentsPasswordHash}
}

// findBootSecrets reports whether Parameter Store holds a boot secret.
func (env environment) findBootSecrets() (bool, string) {
	var paths []string
	for _, name := range bootSecretNames() {
		paths = append(paths, env.settings.VMParameterPath+name)
	}
	found, failure := machine.GetParameterNames(paths)
	return failure == "" && len(found) > 0, failure
}

// deleteBootSecrets deletes the boot secrets, and changes nothing while Parameter Store holds
// neither. Its caller has seen PostgreSQL accept connections on a boot that stored them.
func (env environment) deleteBootSecrets() string {
	found, failure := env.findBootSecrets()
	if failure != "" || !found {
		return failure
	}
	return parameters.Delete(env.settings.VMParameterPath, bootSecretNames(), false)
}

// removeBootSecretsOnceAccepting deletes the boot secrets once PostgreSQL accepts connections. An
// answer proves that a boot stored them only when every boot of the VM began after their last
// write, as after provision creates the VM.
func (env environment) removeBootSecretsOnceAccepting() string {
	tunnelName, rootsPEM, failure := env.fetchTunnelNameAndRoots()
	if failure != "" {
		return failure
	}
	_, failure = waitForPostgreSQL(tunnelName, rootsPEM, true, nil, false)
	if failure != "" {
		return failure
	}
	return env.deleteBootSecrets()
}

// rebootVM reboots the VM so that it reads its parameters and pending secrets, and removes the boot
// secrets once the new boot accepts connections. Each boot makes the key of PostgreSQL's certificate
// anew, so an answer under another key than the one read before the reboot comes from a later boot.
func (env environment) rebootVM(instanceID string) string {
	tunnelName, rootsPEM, failure := env.fetchTunnelNameAndRoots()
	if failure != "" {
		return failure
	}
	machine.Log("vm-resources is reading the key of PostgreSQL's certificate over WireGuard, which tells the running boot from the next.")
	running, failure := waitForPostgreSQL(tunnelName, rootsPEM, false, nil, false)
	if failure != "" {
		return failure
	}
	if len(running) == 0 {
		return "PostgreSQL answered over WireGuard under no certificate key, which tells no boot from the next."
	}
	failure = machine.RebootInstance(instanceID)
	if failure != "" {
		return failure
	}
	machine.Log("vm-resources is rebooting the VM and waiting until PostgreSQL accepts connections under a new certificate key.")
	_, failure = waitForPostgreSQL(tunnelName, rootsPEM, true, running, true)
	if failure != "" {
		return failure
	}
	return env.deleteBootSecrets()
}
