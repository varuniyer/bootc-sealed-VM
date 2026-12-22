// Package resources holds the commands of vm-resources. Each runs one operator task, and a rerun
// with unchanged arguments, settings, and secrets changes nothing.
package resources

import (
	"commands"
	"encoding/hex"
	"strconv"
	"strings"
	"vm-resources/awsconfig"
	"vm-resources/desec"
	"vm-resources/machine"
	"vm-resources/parameters"
	"vm-resources/prompt"
)

// command is one command's name, the usage of its arguments, what it does, and the function that runs it
// with the arguments after its name and returns its failure.
type command struct {
	name    string
	usage   string
	summary string
	run     func(arguments []string) string
}

const noArgumentsFailure = "the command takes no arguments"

// noArguments returns the run function of a command that takes no arguments and runs method on its
// environment.
func noArguments(method func(environment) string) func([]string) string {
	return func(arguments []string) string {
		if len(arguments) > 0 {
			return noArgumentsFailure
		}
		env, failure := loadEnvironment()
		if failure != "" {
			return failure
		}
		return method(env)
	}
}

// commandTable lists the commands in the order of their names, which usageText prints and Run
// dispatches by.
var commandTable = []command{
	{name: "add-device", usage: "[--operator] <name>", summary: "Add a device, whose WireGuard public key and preshared key are on stdin, to the VM's peers", run: func(arguments []string) string {
		operator := false
		rest := arguments
		if len(rest) > 0 && (rest[0] == "--operator" || rest[0] == "-operator") {
			operator = true
			rest = rest[1:]
		}
		// The name becomes a key of pending-secrets, which the VM's boot stores as a file.
		if len(rest) != 1 || !commands.IsSecretStoreKey(rest[0]) {
			return "usage: add-device [--operator] <name>, where the name holds letters, digits, '.', '_', and '-'"
		}
		var keys []string
		for index, name := range []string{"public key", "preshared key"} {
			line, ok := machine.ReadStdinLine()
			if !ok {
				return "stdin cannot be read"
			}
			key := strings.Trim(line, " \t\n\v\f\r")
			if !commands.IsWireguardKey(key) {
				return "line " + strconv.Itoa(index+1) + " of stdin holds no WireGuard " + name + ", which is 32 bytes in base64"
			}
			keys = append(keys, key)
		}
		env, failure := loadEnvironment()
		if failure != "" {
			return failure
		}
		return env.addDevice(rest[0], keys[0], keys[1], operator)
	}},
	{name: "apply-settings", summary: "Make the running deployment match settings.json and infrastructure.yaml, and reboot the VM when it writes a parameter that differed", run: noArguments(environment.applySettings)},
	{name: "change-mail-password", summary: "Send the VM a new mail password, and reboot it", run: noArguments(environment.changeMailPassword)},
	{name: "change-relay-password", summary: "Send the VM a new Forward Email relay password, and reboot it", run: noArguments(environment.changeRelayPassword)},
	{name: "create-codecommit-repositories", summary: "Create this repository's and the website's CodeCommit repositories", run: func(arguments []string) string {
		// This repository's and the website's CodeCommit repositories stay outside the stack, so
		// the operator can push before the first provision.
		if len(arguments) > 0 {
			return noArgumentsFailure
		}
		deploymentSettings, failure := loadSettingsAndAWS()
		if failure != "" {
			return failure
		}
		names := []string{deploymentSettings.Repository, deploymentSettings.WebsiteRepository}
		for i := 0; i < len(names); i++ {
			found, failure := machine.GetRepository(names[i])
			if failure != "" {
				return failure
			}
			if !found {
				failure = machine.CreateRepository(names[i])
				if failure != "" {
					return failure
				}
				machine.Log("create-codecommit-repositories created the CodeCommit repository " + names[i] + ".")
			}
		}
		return ""
	}},
	{name: "create-ses-identity", summary: "Create the SES identity of <DOMAIN> and publish the DNS records that it needs", run: func(arguments []string) string {
		// SES holds the identity's DKIM tokens, so no typed value reaches a command line. Easy DKIM's
		// CNAME records point into the zone that SES names, and the MAIL FROM domain's MX and SPF records
		// let SPF align with <DOMAIN> for DMARC.
		if len(arguments) > 0 {
			return noArgumentsFailure
		}
		env, failure := loadEnvironment()
		if failure != "" {
			return failure
		}
		region, failure := awsconfig.Configure()
		if failure != "" {
			return failure
		}
		domain := env.settings.Domain
		mailFromDomain := "bounce." + domain
		identity, found, failure := machine.GetEmailIdentity(domain)
		if failure != "" {
			return failure
		}
		if !found {
			failure = machine.CreateEmailIdentity(domain)
			if failure != "" {
				return failure
			}
			machine.Log("create-ses-identity created the SES identity " + domain + " in " + region + ".")
			identity, _, failure = machine.GetEmailIdentity(domain)
			if failure != "" {
				return failure
			}
		}
		if len(identity.DKIMTokens) == 0 || identity.DKIMZone == nil {
			return "the SES identity of " + domain + " holds no Easy DKIM tokens, so it signs with a key that only SES holds, which this command cannot publish"
		}
		if identity.MailFromDomain == nil || *identity.MailFromDomain != mailFromDomain {
			failure = machine.PutEmailIdentityMailFromDomain(domain, mailFromDomain)
			if failure != "" {
				return failure
			}
			machine.Log("create-ses-identity set the MAIL FROM domain of " + domain + " to " + mailFromDomain + ".")
		}
		tokenManagementToken, failure := prompt.ReadSecret("deSEC token-management token")
		if failure != "" {
			return failure
		}
		return env.withRunToken("create-ses-identity", tokenManagementToken, func(runToken desec.RunToken) string {
			var rrsets []plannedRRset
			for _, token := range identity.DKIMTokens {
				rrsets = appendRRset(rrsets, token+"._domainkey."+domain, "CNAME", token+"."+*identity.DKIMZone+".")
			}
			// SES accepts exactly one MX record at the MAIL FROM domain.
			rrsets = appendRRset(rrsets, mailFromDomain, "MX", "10 feedback-smtp."+region+".amazonses.com.")
			rrsets = appendSPF(rrsets, mailFromDomain, "v=spf1 include:amazonses.com ~all")
			_, written, failure := writeRRsets(runToken, rrsets)
			if failure != "" {
				return failure
			}
			if written {
				machine.Log("create-ses-identity wrote the SES records of " + domain + ".")
			} else {
				machine.Log("The SES records of " + domain + " are unchanged.")
			}
			return ""
		})
	}},
	{name: "deprovision", summary: "Remove everything provision made, the VM and its data included, once the operator confirms", run: noArguments(environment.deprovision)},
	{name: "provision", summary: "Create the deployment and its VM while no VM exists", run: noArguments(environment.provision)},
	{name: "publish-tlsa", summary: "Pin the key of Stalwart's certificate in the TLSA record of mail.<DOMAIN>", run: func(arguments []string) string {
		// The command pins the key of the certificate that Stalwart serves on the VM's port 25 in a
		// TLSA record of usage 3, selector 1, and matching type 1. It changes nothing when the check
		// of the certificate fails, so a record that pins the current key stays.
		if len(arguments) > 0 {
			return noArgumentsFailure
		}
		env, failure := loadEnvironment()
		if failure != "" {
			return failure
		}
		path := env.settings.VMParameterPath
		domain, foundDomain, failure := parameters.Fetch(path, parameters.Domain)
		if failure != "" {
			return failure
		}
		tunnelName, foundName, failure := parameters.Fetch(path, parameters.TunnelName)
		if failure != "" {
			return failure
		}
		if !foundDomain || !foundName {
			return "Parameter Store holds no domain or tunnel-name. Run ./vm-resources provision first (see README)"
		}
		failure = checkTunnelName(tunnelName, env.settings.Domain)
		if failure != "" {
			return failure
		}
		rootsPEM, ok := machine.ReadFile("letsencrypt-roots.pem")
		if !ok {
			return "letsencrypt-roots.pem cannot be read"
		}
		if !machine.ParsesAsCertificates(rootsPEM) {
			return "letsencrypt-roots.pem holds no certificate"
		}
		tokenManagementToken, failure := prompt.ReadSecret("deSEC token-management token")
		if failure != "" {
			return failure
		}
		// Only operator devices reach the VM's port 25 over WireGuard (see nftables.conf).
		publicKey, failure := machine.SMTPServerKey(tunnelName, "25", mailNameOf(domain), rootsPEM)
		if failure != "" {
			return tunnelName + ":25 served no certificate that validates for " + mailNameOf(domain) +
				", so the TLSA record is unchanged. This machine must be an operator device (see README): " + failure
		}
		return env.withRunToken("publish-tlsa", tokenManagementToken, func(runToken desec.RunToken) string {
			name := tlsaNameOf(domain)
			record := "3 1 1 " + hex.EncodeToString(machine.SHA256(publicKey))
			_, written, failure := writeRRsets(runToken, []plannedRRset{{name: name, Type: "TLSA", records: []string{record}}})
			if failure != "" {
				return failure
			}
			if written {
				machine.Log("publish-tlsa set " + name + " to " + record + ".")
			} else {
				machine.Log(name + " already holds " + record + ".")
			}
			return ""
		})
	}},
	{name: "region", summary: "Print the AWS region that containers/policy.json names", run: func(arguments []string) string {
		// region lets a shell that runs the AWS CLI take the region from containers/policy.json alone.
		if len(arguments) > 0 {
			return noArgumentsFailure
		}
		region, failure := awsconfig.Configure()
		if failure != "" {
			return failure
		}
		machine.WriteStdout(region + "\n")
		return ""
	}},
	{name: "remove-boot-secrets", summary: "Remove the boot secrets once a VM that provision creates after this command starts accepts connections", run: noArguments(func(env environment) string {
		found, failure := env.findBootSecrets()
		if failure != "" || !found {
			return failure
		}
		_, vmFound, failure := findVM()
		if failure != "" {
			return failure
		}
		if vmFound {
			return "the VM exists, and this run saw no boot of it begin, so it cannot tell whether a boot has stored the boot secrets. Run again the command that stopped: provision removes them after the VM's first boot, and add-device, change-mail-password, and change-relay-password reboot the VM and remove them after its next boot (see README)"
		}
		return env.removeBootSecretsOnceAccepting()
	})},
	{name: "remove-device", usage: "<name>", summary: "Remove a device from the VM's peers", run: func(arguments []string) string {
		if len(arguments) != 1 {
			return "usage: remove-device <name>"
		}
		env, failure := loadEnvironment()
		if failure != "" {
			return failure
		}
		path := env.settings.VMParameterPath
		devices, failure := fetchDevices(path)
		if failure != "" {
			return failure
		}
		var kept []deviceEntry
		for i := 0; i < len(devices); i++ {
			if devices[i].Name != arguments[0] {
				kept = append(kept, devices[i])
			}
		}
		if len(kept) == len(devices) {
			return ""
		}
		return putDevices(path, kept)
	}},
	{name: "request-ses-production-access", summary: "Ask AWS to lift the SES sandbox's limits once SES has verified the identity of <DOMAIN>", run: noArguments(func(env environment) string {
		// AWS leaves a request unchanged while it reviews it, and it names a verified identity as the
		// way to get a request approved faster, so the command asks once SES has verified the identity.
		region, failure := awsconfig.Configure()
		if failure != "" {
			return failure
		}
		account, failure := machine.GetEmailAccount()
		if failure != "" {
			return failure
		}
		if account.ProductionAccess {
			machine.Log("SES in " + region + " already lifts the sandbox's limits.")
			return ""
		}
		if account.ReviewStatus != nil {
			switch *account.ReviewStatus {
			case "PENDING":
				machine.Log("AWS is reviewing the request for SES in " + region + ".")
				return ""
			case "DENIED", "FAILED":
				return "AWS ended its review of the request for SES in " + region + " as " + *account.ReviewStatus + ", so this command stops without sending a second request"
			}
		}
		domain := env.settings.Domain
		identity, found, failure := machine.GetEmailIdentity(domain)
		if failure != "" {
			return failure
		}
		if !found || !identity.Verified {
			return "SES has not verified an identity for " + domain + " in " + region + ". Run create-ses-identity, and run this command again once SES verifies the identity"
		}
		failure = machine.RequestProductionAccess("https://" + domain)
		if failure != "" {
			return failure
		}
		machine.Log("request-ses-production-access asked AWS to lift the sandbox's limits for SES in " + region + ". AWS answers within 96 hours.")
		return ""
	})},
	{name: "reserve-address", summary: "Allocate the VM's Elastic IP address", run: func(arguments []string) string {
		// The address stays this account's across reprovisioning, so DNS never names an address that
		// AWS can give another account.
		if len(arguments) > 0 {
			return noArgumentsFailure
		}
		_, failure := awsconfig.Configure()
		if failure != "" {
			return failure
		}
		addresses, failure := machine.DescribeAddressesNamed(addressName)
		if failure != "" {
			return failure
		}
		if len(addresses) > 1 {
			return strconv.Itoa(len(addresses)) + " Elastic IP addresses are named " + addressName
		}
		if len(addresses) == 1 {
			return ""
		}
		publicIP, failure := machine.AllocateAddress(addressName)
		if failure != "" {
			return failure
		}
		machine.Log("reserve-address allocated " + publicIP + " as " + addressName + ".")
		return ""
	}},
}

// usageText returns the usage of vm-resources, with one line for each command.
func usageText() string {
	usage := "Usage: ./vm-resources <command> [arguments]\n\nCommands:"
	for i := 0; i < len(commandTable); i++ {
		line := commandTable[i].name
		if commandTable[i].usage != "" {
			line = line + " " + commandTable[i].usage
		}
		for len(line) < 32 {
			line = line + " "
		}
		usage = usage + "\n  " + line + " " + commandTable[i].summary
	}
	return usage
}

// Run runs the command that arguments name, with the arguments after its name, and returns the
// exit status of the process. Each command returns through its deferred cleanup when a signal
// arrives.
func Run(arguments []string) int {
	if len(arguments) == 1 && (arguments[0] == "help" || arguments[0] == "-h" || arguments[0] == "--help") {
		machine.WriteStdout(usageText() + "\n")
		return 0
	}
	if len(arguments) < 1 {
		machine.Log(usageText())
		return 2
	}
	for i := 0; i < len(commandTable); i++ {
		if commandTable[i].name == arguments[0] {
			failure := commandTable[i].run(arguments[1:])
			if failure != "" {
				machine.Log("vm-resources " + arguments[0] + ": " + failure)
				return 1
			}
			return 0
		}
	}
	machine.Log("vm-resources has no command " + strconv.Quote(arguments[0]) + ".")
	machine.Log(usageText())
	return 2
}
