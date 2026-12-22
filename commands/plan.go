package commands

import "strings"

// banPeriod is how long Stalwart keeps a ban, one hour in milliseconds.
const banPeriod = "3600000"

// maxMessageSize is the largest message in bytes that Stalwart accepts, 50 MB.
const maxMessageSize = "50000000"

// StalwartPlan returns Stalwart's settings as one stalwart-cli apply operation on each line, parents
// first, which stalwart-apply.sh applies. Each text is printable ASCII, and without acme, as
// check-plan.sh applies it, the plan creates no AcmeProvider.
func StalwartPlan(acme bool, domain string, mailAliasDomains string, acmeEmail string, dkimSelector string, mailUser string, tunnelName string, relayHost string, relayUsername string, mailPasswordHash string) (string, bool) {
	if !isPrintable(domain) || !isPrintable(mailAliasDomains) || !isPrintable(acmeEmail) || !isPrintable(dkimSelector) ||
		!isPrintable(mailUser) || !isPrintable(tunnelName) || !isPrintable(relayHost) || !isPrintable(relayUsername) || !isPrintable(mailPasswordHash) {
		return "", false
	}
	mailboxAddress := quote(mailUser + "@" + domain)
	acmeProvider := ""
	certificateManagement := "{\"@type\":\"Manual\"}"
	if acme {
		// Stalwart writes each challenge's TXT record through deSEC, so the certificate also covers the
		// tunnel name, whose address no other challenge reaches. Renewals keep the key that the DANE
		// TLSA record pins (see the publish-tlsa command in vm-resource-commands/run.go).
		acmeProvider = "{\"@type\":\"upsert\",\"object\":\"AcmeProvider\",\"matchOn\":[\"description\"],\"value\":{\"acme\":{\"description\":\"Let's Encrypt\"," +
			"\"challengeType\":\"Dns01\",\"contact\":{" + quote(acmeEmail) + ":true},\"reuseKey\":true}}}\n"
		certificateManagement = "{\"@type\":\"Automatic\",\"acmeProviderId\":\"#acme\",\"subjectAlternativeNames\":{\"mail\":true," + quote(tunnelName) + ":true}}"
	}
	var aliases []string
	for _, name := range SplitDomains(mailAliasDomains) {
		aliases = append(aliases, quote(name)+":true")
	}
	return acmeProvider +
		// vm-resources provision makes this deSEC token, which writes only the certificate's two
		// _acme-challenge TXT records and only from the VM's address.
		"{\"@type\":\"upsert\",\"object\":\"DnsServer\",\"matchOn\":[\"description\"],\"value\":{\"desec\":{\"@type\":\"DeSEC\",\"description\":\"deSEC\"," +
		"\"secret\":{\"@type\":\"File\",\"filePath\":\"/run/stalwart/desec-token\"}}}}\n" +
		// vm-resources provision makes the DKIM key and publishes its record. Stalwart answers DNS-01
		// challenges only under automatic DNS management, and it builds DMARC's record from the report
		// address, which the plan clears, so it writes only the challenges.
		"{\"@type\":\"upsert\",\"object\":\"Domain\",\"matchOn\":[\"name\"],\"value\":{\"domain\":{\"name\":" + quote(domain) +
		",\"aliases\":{" + strings.Join(aliases, ",") + "},\"certificateManagement\":" + certificateManagement + ",\"dkimManagement\":{\"@type\":\"Manual\"}," +
		"\"dnsManagement\":{\"@type\":\"Automatic\",\"dnsServerId\":\"#desec\",\"publishRecords\":{\"dmarc\":true}},\"reportAddressUri\":null," +
		// Stalwart delivers mail for every address at the mail domains, postmaster@ and abuse@ among
		// them, to the one mailbox.
		"\"catchAllAddress\":" + mailboxAddress + "}}}\n" +
		"{\"@type\":\"upsert\",\"object\":\"DkimSignature\",\"matchOn\":[\"selector\"],\"value\":{\"dkim\":{\"@type\":\"Dkim1RsaSha256\",\"domainId\":\"#domain\"," +
		"\"selector\":" + quote(dkimSelector) + ",\"privateKey\":{\"@type\":\"File\",\"filePath\":\"/run/stalwart/dkim-key\"}}}}\n" +
		// The quota is 40 GiB in bytes, and it covers the account's mail, files, calendars, and contacts.
		"{\"@type\":\"upsert\",\"object\":\"Account\",\"matchOn\":[\"name\"],\"value\":{\"user\":{\"@type\":\"User\",\"name\":" + quote(mailUser) +
		",\"domainId\":\"#domain\",\"credentials\":{\"0\":{\"@type\":\"Password\",\"secret\":" + quote(mailPasswordHash) + "}}," +
		"\"quotas\":{\"maxDiskQuota\":42949672960}}}}\n" +
		// Only port 25 accepts connections from the internet. The others bind the tunnel address, so a
		// ban covers the peer whose address Stalwart sees, and every listener takes the connection's
		// address. nftables.conf redirects the tunnel's 443 to 8443, since Caddy's socket holds 443.
		"{\"@type\":\"reconcile\",\"object\":\"NetworkListener\",\"matchOn\":[\"name\"],\"value\":{" +
		"\"smtp\":{\"name\":\"smtp\",\"protocol\":\"smtp\",\"bind\":{\"0.0.0.0:25\":true},\"overrideProxyTrustedNetworks\":{}}," +
		"\"submission\":{\"name\":\"submission\",\"protocol\":\"smtp\",\"bind\":{\"10.0.0.1:465\":true},\"useTls\":true,\"implicitTls\":true,\"overrideProxyTrustedNetworks\":{}}," +
		"\"imap\":{\"name\":\"imap\",\"protocol\":\"imap\",\"bind\":{\"10.0.0.1:993\":true},\"useTls\":true,\"implicitTls\":true,\"overrideProxyTrustedNetworks\":{}}," +
		"\"https\":{\"name\":\"https\",\"protocol\":\"http\",\"bind\":{\"10.0.0.1:8443\":true},\"useTls\":true,\"implicitTls\":true,\"overrideProxyTrustedNetworks\":{}}}}\n" +
		// The client's address is the connection's own, and a client writes its own X-Forwarded-For.
		// Stalwart keeps the setting in its store, so the plan states it.
		"{\"@type\":\"update\",\"object\":\"Http\",\"value\":{\"clientIpSource\":\"peer\"}}\n" +
		// Stalwart's default keeps each type of ban forever, and the running server has no admin to
		// remove one. A ban lasts an hour, and the reconcile with no items deletes each stored BlockedIp.
		"{\"@type\":\"update\",\"object\":\"Security\",\"value\":{\"authBanPeriod\":" + banPeriod + ",\"abuseBanPeriod\":" + banPeriod + ",\"loiterBanPeriod\":" + banPeriod + ",\"scanBanPeriod\":" + banPeriod + "}}\n" +
		"{\"@type\":\"reconcile\",\"object\":\"BlockedIp\",\"matchOn\":[\"address\"],\"value\":{}}\n" +
		// Stalwart advertises Web Push with VAPID (RFC 9749), which mail clients' JMAP push needs, only
		// while the Web Push key is set.
		"{\"@type\":\"update\",\"object\":\"Jmap\",\"value\":{\"webPushKey\":{\"@type\":\"File\",\"filePath\":\"/run/stalwart/web-push-key\"}," +
		"\"webPushContact\":" + quote("mailto:postmaster@"+domain) + "}}\n" +
		// Every port but 25 requires a login, and only a logged-in session relays to another domain.
		// Both are Stalwart's defaults, and the plan states them so the store holds them under every release.
		"{\"@type\":\"update\",\"object\":\"MtaStageAuth\",\"value\":{\"saslMechanisms\":{\"match\":{\"0\":{\"if\":\"local_port == 465\",\"then\":\"[plain, login]\"}},\"else\":\"false\"}," +
		"\"require\":{\"match\":{},\"else\":\"local_port != 25\"}}}\n" +
		"{\"@type\":\"update\",\"object\":\"MtaStageRcpt\",\"value\":{\"allowRelaying\":{\"match\":{},\"else\":\"!is_empty(authenticated_as)\"}}}\n" +
		// MtaStageData's limit covers a message that arrives by SMTP, and Email's covers one that the
		// mailbox submits by JMAP.
		"{\"@type\":\"update\",\"object\":\"MtaStageData\",\"value\":{\"maxMessageSize\":{\"match\":{},\"else\":\"" + maxMessageSize + "\"}}}\n" +
		"{\"@type\":\"update\",\"object\":\"Email\",\"value\":{\"maxMessageSize\":" + maxMessageSize + "}}\n" +
		// The Account's quota bounds only what is delivered. With no key, one counter holds every queued
		// message's bytes, and a message that would pass 5 GiB gets a 452.
		"{\"@type\":\"reconcile\",\"object\":\"MtaQueueQuota\",\"matchOn\":[\"description\"],\"value\":{\"queue\":{\"description\":\"Queue size\",\"enable\":true,\"key\":{},\"size\":5368709120}}}\n" +
		// Stalwart sends no DMARC, SPF, DKIM, or TLS reports, so the VM sends only the mailbox's own mail.
		"{\"@type\":\"update\",\"object\":\"DmarcReportSettings\",\"value\":{\"aggregateSendFrequency\":{\"else\":\"disable\"},\"failureSendFrequency\":{\"else\":\"false\"}}}\n" +
		"{\"@type\":\"update\",\"object\":\"SpfReportSettings\",\"value\":{\"sendFrequency\":{\"else\":\"false\"}}}\n" +
		"{\"@type\":\"update\",\"object\":\"DkimReportSettings\",\"value\":{\"sendFrequency\":{\"else\":\"false\"}}}\n" +
		"{\"@type\":\"update\",\"object\":\"TlsReportSettings\",\"value\":{\"sendFrequency\":{\"else\":\"disable\"}}}\n" +
		// The spam filter reads its rule set from the file the image contains. A task is deleted once it
		// runs, so each boot's task loads the rule set of the image that booted.
		"{\"@type\":\"update\",\"object\":\"SpamSettings\",\"value\":{\"spamFilterRulesUrl\":\"file:///usr/share/stalwart/spam-filter-rules.json.gz\"}}\n" +
		"{\"@type\":\"create\",\"object\":\"Task\",\"value\":{\"spam_filter_rules_update\":{\"@type\":\"SpamFilterMaintenance\",\"maintenanceType\":\"updateRules\"," +
		"\"status\":{\"@type\":\"Pending\",\"due\":\"2000-01-01T00:00:00Z\"}}}}\n" +
		// The WebUI bundle carries no signature, so the server neither downloads nor serves it.
		"{\"@type\":\"reconcile\",\"object\":\"Application\",\"matchOn\":[\"description\"],\"value\":{\"webui\":{\"description\":\"Stalwart Web Interface\",\"enable\":false," +
		"\"resourceUrl\":\"file:///nonexistent\",\"urlPrefix\":{\"/admin\":true}}}}\n" +
		// EC2 blocks outbound port 25, so every message for another domain goes out through SES's SMTP
		// interface, which logs in with an IAM user's access key ID and the password derived from its secret.
		"{\"@type\":\"upsert\",\"object\":\"MtaRoute\",\"matchOn\":[\"name\"],\"value\":{\"relay\":{\"@type\":\"Relay\",\"name\":\"relay\",\"host\":" + quote(relayHost) + "," +
		"\"port\":465,\"implicitTls\":true,\"allowInvalidCerts\":false,\"auth\":{\"@type\":\"Basic\",\"username\":" + quote(relayUsername) + "," +
		"\"secret\":{\"@type\":\"File\",\"filePath\":\"/run/stalwart/relay-password\"}}}}}\n" +
		// Stalwart's default retries a failed TLS handshake without certificate checks, which would send
		// the relay password to whatever server answers. An update merges into the stored expression, so
		// the empty match clears the default's retry rule.
		"{\"@type\":\"update\",\"object\":\"MtaOutboundStrategy\",\"value\":{\"route\":{\"match\":{\"0\":{\"if\":\"is_local_domain(rcpt_domain)\",\"then\":\"'local'\"}},\"else\":\"'relay'\"}," +
		"\"tls\":{\"match\":{},\"else\":\"'default'\"}}}\n" +
		// journald captures stdout and forwards it to the serial console.
		"{\"@type\":\"reconcile\",\"object\":\"Tracer\",\"matchOn\":[\"@type\"],\"value\":{\"stdout\":{\"@type\":\"Stdout\",\"buffered\":false}}}\n" +
		"{\"@type\":\"update\",\"object\":\"SystemSettings\",\"value\":{\"defaultHostname\":" + quote("mail."+domain) + ",\"defaultDomainId\":\"#domain\",\"proxyTrustedNetworks\":{}}}\n", true
}

// SplitDomains returns the domains of an alias-domains parameter, none for the "," that stands for
// an empty list.
func SplitDomains(value string) []string {
	var domains []string
	for _, part := range strings.Split(value, ",") {
		domain := strings.Trim(part, " \t\n\v\f\r")
		if domain != "" {
			domains = append(domains, domain)
		}
	}
	return domains
}
