package resources

import (
	"commands"
	"encoding/hex"
	"strconv"
	"strings"
	"vm-resources/desec"
	"vm-resources/kms"
	"vm-resources/machine"
	"vm-resources/parameters"
	"vm-resources/settings"
	"vm-resources/text"
)

const (
	// vmName names the VM in EC2.
	vmName       = "sealed-go-linux-vm"
	dkimSelector = "mail"
	// addressName tags the VM's Elastic IP address, which provision and apply-settings find by it.
	addressName = "sealed-go-linux-ip"
	// vmDesecTokenName names the deSEC token that solomail writes its DNS records through.
	vmDesecTokenName = "solomail"
)

// environment holds what the commands that change the deployment take from settings.json and the checkout, and the
// address of deSEC's API, which a test replaces. publishesPGPKey tells whether the checkout holds commands.PGPPublicKeyFile. Every call outside the program goes through
// machine, whose test hooks replace AWS, the terminal, and the VM's servers.
type environment struct {
	settings        settings.Settings
	desecAPI        string
	publishesPGPKey bool
}

func loadEnvironment() (environment, string) {
	deploymentSettings, failure := loadSettingsAndAWS()
	return environment{settings: deploymentSettings, desecAPI: "https://desec.io/api/v1", publishesPGPKey: commands.PublishesPGPKey("", func(path string) bool {
		_, found := machine.ReadFile(path)
		return found
	})}, failure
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

// unterminated lists the states of an instance that EC2 has yet to terminate.
var unterminated = []string{"pending", "running", "stopping", "stopped"}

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
	ids, failure := findInstances(vmName, unterminated)
	if failure != "" || len(ids) == 0 {
		return "", false, failure
	}
	if len(ids) > 1 {
		return "", false, strconv.Itoa(len(ids)) + " instances are named " + vmName
	}
	return ids[0], true, ""
}

// ensureBuilderKey makes the builder key while none carries its alias.
func (env environment) ensureBuilderKey(accountID string) string {
	key := kms.BuilderKey(env.settings)
	if failure := kms.EnsureKey(key, kms.BuilderPolicy(accountID)); failure != "" {
		return "could not configure the key " + key.Alias + ": " + failure
	}
	return ""
}

// requireVM returns the VM's instance ID, and fails while no VM exists.
func (env environment) requireVM() (string, string) {
	vmInstanceID, found, failure := findVM()
	if failure == "" && !found {
		failure = "no VM exists. Run ./vm-resources provision first (see README)"
	}
	return vmInstanceID, failure
}

// findVMAMI returns the AMI that a build registered under name, and false while none exists.
func findVMAMI(name string) (machine.Image, bool, string) {
	images, failure := machine.DescribeImages("self", name)
	if failure != "" || len(images) == 0 {
		return machine.Image{}, false, failure
	}
	return images[0], true, ""
}

// findAddress returns the sealed-go-linux-ip address, which reserve-address allocates.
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

// newBootRequest returns a new boot-request secret, whose value only a boot that reads it can log.
func newBootRequest() (machine.KeyValue, string) {
	random, ok := machine.RandomBytes(16)
	if !ok {
		return machine.KeyValue{}, "no random boot request could be made"
	}
	return machine.KeyValue{Key: parameters.BootRequestSecret, Value: hex.EncodeToString(random)}, ""
}

// bootRequestStored reports whether the VM's console output shows that a boot stored the pending
// secrets that hold bootRequest, in the line that boot-configuration logs once it has stored them.
func bootRequestStored(vmInstanceID string, bootRequest string) (bool, string) {
	output, failure := machine.ConsoleOutput(vmInstanceID)
	return failure == "" && strings.Contains(output, "boot-configuration: stored boot request "+bootRequest), failure
}

// removeBootSecretsOnceStored deletes pending-secrets once the VM's console output shows that a boot
// stored the ones that hold bootRequest.
func (env environment) removeBootSecretsOnceStored(vmInstanceID string, bootRequest string) string {
	for {
		stored, failure := bootRequestStored(vmInstanceID, bootRequest)
		if failure != "" {
			return failure
		}
		if stored {
			return parameters.Delete(env.settings.VMParameterPath, []string{parameters.PendingSecrets})
		}
		if !machine.Pause(text.PollSeconds, false) {
			return text.Interrupted
		}
	}
}

// rebootVM hands secrets to the VM through a reboot. Each call makes a new boot request, so the console
// line of an earlier boot, which read other secrets, never removes these.
func (env environment) rebootVM(instanceID string, secrets []machine.KeyValue) string {
	request, failure := newBootRequest()
	if failure != "" {
		return failure
	}
	_, failure = parameters.AddPendingSecrets(env.settings.VMParameterPath, append(secrets, request))
	if failure != "" {
		return failure
	}
	failure = machine.RebootInstance(instanceID)
	if failure != "" {
		return failure
	}
	machine.Log("vm-resources is rebooting the VM and waiting until its console shows that the boot stored the boot secrets.")
	return env.removeBootSecretsOnceStored(instanceID, request.Value)
}
