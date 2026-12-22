package resources

import (
	"vm-resources/certificates"
	"vm-resources/machine"
	"vm-resources/parameters"
	"vm-resources/prompt"
)

// changeMailPassword sends the VM a bcrypt hash of the mail password and reboots it, unless the
// VM's Stalwart accepts the password and no hash is pending. A pending hash still takes a reboot.
func (env environment) changeMailPassword() string {
	s := env.settings
	vmInstanceID, failure := env.requireVM()
	if failure != "" {
		return failure
	}
	tunnelName, failure := env.fetchTunnelName()
	if failure != "" {
		return failure
	}
	password, failure := prompt.ReadBcryptPassword("Mail password for " + s.MailUser + "@" + s.Domain)
	if failure != "" {
		return failure
	}
	pending, failure := parameters.FetchPendingSecrets(s.VMParameterPath)
	if failure != "" {
		return failure
	}
	pendingHash, hashPending := valueOf(pending, parameters.MailPasswordHashSecret)
	if !hashPending && machine.MailAccepts(tunnelName, s.MailUser, password) {
		return ""
	}
	hash, hashed, failure := hashMailPasswordUnlessPending(pendingHash, hashPending, password)
	if failure != "" {
		return failure
	}
	if hashed {
		_, failure = parameters.AddPendingSecrets(s.VMParameterPath, []machine.KeyValue{{Key: parameters.MailPasswordHashSecret, Value: hash}})
		if failure != "" {
			return failure
		}
	}
	return env.rebootVM(vmInstanceID)
}

// hashMailPasswordUnlessPending returns a new bcrypt hash of password and true, or false while
// the pending mail-password-hash, which hashPending says exists, matches password. bcrypt salts
// every hash, so a matching hash stays.
func hashMailPasswordUnlessPending(pendingHash string, hashPending bool, password string) (string, bool, string) {
	if hashPending && machine.BcryptMatches(pendingHash, password) {
		return "", false, ""
	}
	hash, ok := machine.BcryptHash(password, 12)
	if !ok {
		return "", false, "bcrypt cannot hash the mail password"
	}
	return hash, true, ""
}

// smtpUserName names the IAM user whose access key logs Stalwart in to SES's SMTP interface.
const smtpUserName = "bootc-ses-smtp"

// newRelayLogin gives smtpUserName one new access key, which replaces the user's earlier keys, and
// returns the key's ID with the relay password that SES derives from its secret. The user may send
// only as an address at the domain, through the domain's SES identity.
func (env environment) newRelayLogin() (string, string, string) {
	accountID, failure := machine.AccountID()
	if failure != "" {
		return "", "", failure
	}
	region := machine.Region()
	key, failure := machine.CreateSMTPAccessKey(smtpUserName, `{"Version":"2012-10-17","Statement":[{"Effect":"Allow","Action":"ses:SendRawEmail","Resource":"arn:aws:ses:`+region+`:`+accountID+
		`:identity/`+env.settings.Domain+`","Condition":{"StringLike":{"ses:FromAddress":"*@`+env.settings.Domain+`"}}}]}`)
	if failure != "" {
		return "", "", failure
	}
	return key.ID, certificates.SESSMTPPassword(key.Secret, region), ""
}

// changeRelayPassword gives the VM a new SES login and reboots it. While a relay password is
// pending, a stopped run's login is the one it sends, so a rerun makes no second key.
func (env environment) changeRelayPassword() string {
	path := env.settings.VMParameterPath
	vmInstanceID, failure := env.requireVM()
	if failure != "" {
		return failure
	}
	// The reboot connects to the tunnel name, so the check precedes every write.
	_, failure = env.fetchTunnelName()
	if failure != "" {
		return failure
	}
	pending, failure := parameters.FetchPendingSecrets(path)
	if failure != "" {
		return failure
	}
	_, relayPending := valueOf(pending, parameters.RelayPasswordSecret)
	if !relayPending {
		username, password, failure := env.newRelayLogin()
		if failure != "" {
			return failure
		}
		// The username comes first, so a run that stops before the pending secret leaves no pending
		// password that pairs with the old username.
		stored, _, failure := parameters.Fetch(path, parameters.RelayUsername)
		if failure != "" {
			return failure
		}
		_, failure = putIfChanged(path, []machine.KeyValue{{Key: parameters.RelayUsername, Value: stored}},
			[]machine.KeyValue{{Key: parameters.RelayUsername, Value: username}})
		if failure != "" {
			return failure
		}
		_, failure = parameters.AddPendingSecrets(path, []machine.KeyValue{{Key: parameters.RelayPasswordSecret, Value: password}})
		if failure != "" {
			return failure
		}
	}
	return env.rebootVM(vmInstanceID)
}
