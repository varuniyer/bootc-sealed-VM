package resources

import (
	"commands"
	"encoding/hex"
	"slices"
	"strconv"
	"strings"
	"vm-resources/desec"
	"vm-resources/machine"
)

// plannedRRset names an RRset in full. An SPF plannedRRset holds one SPF value and keeps the TXT
// set's other values.
type plannedRRset struct {
	name    string
	Type    string
	records []string
	spf     bool
}

// deploymentNames holds the names and values that the records derive from.
type deploymentNames struct {
	domain              string
	address             string
	dkimSelector        string
	dkimPublicKey       string
	mtaSTSPolicy        string
	websiteAliasDomains []string
	mailAliasDomains    []string
	publishesPGPKey     bool
}

// mtaSTSPolicy returns the policy that solomail serves, which Caddy proxies at mta-sts.<DOMAIN> and
// at mta-sts.<alias> for each mail alias domain. It must match solomail's text byte for byte.
func mtaSTSPolicy(domain string, mode string, maxAge int) string {
	return "version: STSv1\r\nmode: " + mode + "\r\nmx: " + mailNameOf(domain) + "\r\nmax_age: " + strconv.Itoa(maxAge) + "\r\n"
}

func appendRRset(rrsets []plannedRRset, name string, qtype string, value string) []plannedRRset {
	return append(rrsets, plannedRRset{name: name, Type: qtype, records: []string{value}})
}

// appendSPF returns rrsets with the SPF value of name's TXT set, which keeps the set's other values.
func appendSPF(rrsets []plannedRRset, name string, value string) []plannedRRset {
	return append(rrsets, plannedRRset{name: name, Type: "TXT", records: []string{`"` + value + `"`}, spf: true})
}

// rrsetsOf returns the RRsets of names that provision and apply-settings write and deprovision clears.
// Senders fetch the MTA-STS policy again whenever the _mta-sts id changes, so the id hashes the policy.
func rrsetsOf(names deploymentNames) []plannedRRset {
	var rrsets []plannedRRset
	// One TXT string holds at most 255 characters, and the DKIM record exceeds that.
	dkimRecord := "v=DKIM1; k=rsa; p=" + names.dkimPublicKey
	var dkimStrings []string
	for start := 0; start < len(dkimRecord); start = start + 255 {
		end := start + 255
		if end > len(dkimRecord) {
			end = len(dkimRecord)
		}
		dkimStrings = append(dkimStrings, `"`+dkimRecord[start:end]+`"`)
	}
	// DKIM verifiers look up <selector>._domainkey.<DOMAIN> for the public key.
	rrsets = appendRRset(rrsets, names.dkimSelector+"._domainkey."+names.domain, "TXT", strings.Join(dkimStrings, " "))
	// SES's servers send the domain's mail, and its alias domains send none.
	rrsets = appendSPF(rrsets, names.domain, "v=spf1 include:amazonses.com -all")
	mailDomains := append([]string{names.domain}, names.mailAliasDomains...)
	for i := 0; i < len(mailDomains); i++ {
		rrsets = appendRRset(rrsets, mailDomains[i], "MX", "10 "+mailNameOf(names.domain)+".")
	}
	for i := 0; i < len(names.mailAliasDomains); i++ {
		rrsets = appendSPF(rrsets, names.mailAliasDomains[i], "v=spf1 -all")
	}
	// The A records point every served name at the address before Caddy's first certificate
	// requests. The CAA records admit Let's Encrypt alone, through the challenges that Caddy answers
	// for its names and the DNS-01 challenges that solomail answers for mail.<DOMAIN>.
	caddyNames := append([]string{names.domain, "mta-sts." + names.domain}, names.websiteAliasDomains...)
	for i := 0; i < len(names.mailAliasDomains); i++ {
		caddyNames = append(caddyNames, "mta-sts."+names.mailAliasDomains[i])
	}
	if names.publishesPGPKey {
		caddyNames = append(caddyNames, commands.PGPKeyNameOf(names.domain))
	}
	for i := 0; i < len(caddyNames); i++ {
		rrsets = appendRRset(rrsets, caddyNames[i], "A", names.address)
		rrsets = appendRRset(rrsets, caddyNames[i], "CAA", `0 issue "letsencrypt.org; validationmethods=http-01,tls-alpn-01"`)
	}
	rrsets = appendRRset(rrsets, mailNameOf(names.domain), "A", names.address)
	rrsets = appendRRset(rrsets, mailNameOf(names.domain), "CAA", `0 issue "letsencrypt.org; validationmethods=dns-01"`)
	// A website alias domain that receives no mail refuses it with a null MX and sends none.
	for i := 0; i < len(names.websiteAliasDomains); i++ {
		receivesMail := false
		for k := 0; k < len(mailDomains); k++ {
			if mailDomains[k] == names.websiteAliasDomains[i] {
				receivesMail = true
			}
		}
		if !receivesMail {
			rrsets = appendRRset(rrsets, names.websiteAliasDomains[i], "MX", "0 .")
			rrsets = appendSPF(rrsets, names.websiteAliasDomains[i], "v=spf1 -all")
		}
	}
	// solomail derives the id the same way, from the first 16 bytes of the policy's SHA-256.
	policyID := hex.EncodeToString(machine.SHA256([]byte(names.mtaSTSPolicy))[:16])
	for i := 0; i < len(mailDomains); i++ {
		rrsets = appendRRset(rrsets, "_mta-sts."+mailDomains[i], "TXT", `"v=STSv1; id=`+policyID+`"`)
	}
	return rrsets
}

// clearedRRsets returns each RRset of previous whose name and type current lacks, with no values,
// so that writing it deletes the RRset, or removes the SPF value alone from a TXT set.
func clearedRRsets(previous []plannedRRset, current []plannedRRset) []plannedRRset {
	var removed []plannedRRset
	for i := 0; i < len(previous); i++ {
		kept := false
		for _, candidate := range current {
			if candidate.name == previous[i].name && candidate.Type == previous[i].Type {
				kept = true
			}
		}
		if !kept {
			removed = append(removed, plannedRRset{name: previous[i].name, Type: previous[i].Type, records: []string{}, spf: previous[i].spf})
		}
	}
	return removed
}

// writeRRsets writes rrsets through runToken, one PATCH per zone in the order of the zones' names,
// after one read of the account's zones and one of each zone's RRsets. It returns the account's zones
// and whether it wrote any RRset.
func writeRRsets(runToken desec.RunToken, rrsets []plannedRRset) ([]string, bool, string) {
	// deSEC refuses a PATCH that names one RRset twice.
	for i := 0; i < len(rrsets); i++ {
		for k := 0; k < i; k++ {
			if rrsets[k].name == rrsets[i].name && rrsets[k].Type == rrsets[i].Type {
				return nil, false, "the deployment names the " + rrsets[i].Type + " RRset of " + rrsets[i].name + " twice, because an alias domain in settings.json repeats a name that the deployment already uses"
			}
		}
	}
	zones, failure := runToken.FetchZones()
	if failure != "" {
		return nil, false, failure
	}
	// The three slices share their indexes: a zone, the RRsets it holds now, and the ones to write.
	var zoneNames []string
	var current [][]desec.RRset
	var planned [][]desec.RRset
	for i := 0; i < len(rrsets); i++ {
		zone, failure := desec.ZoneOf(zones, rrsets[i].name)
		if failure != "" {
			return nil, false, failure
		}
		index := slices.Index(zoneNames, zone)
		if index < 0 {
			fetched, failure := runToken.FetchRRsets(zone)
			if failure != "" {
				return nil, false, failure
			}
			index = len(zoneNames)
			zoneNames = append(zoneNames, zone)
			current = append(current, fetched)
			planned = append(planned, []desec.RRset{})
		}
		subname := desec.Subname(rrsets[i].name, zone)
		var values []string
		if rrsets[i].spf {
			for _, record := range desec.Records(current[index], subname, "TXT") {
				if !strings.HasPrefix(record, `"v=spf1`) {
					values = append(values, record)
				}
			}
		}
		values = append(values, rrsets[i].records...)
		planned[index] = append(planned[index], desec.RRset{Subname: subname, Type: rrsets[i].Type, Records: values})
	}
	sortedNames := slices.Sorted(slices.Values(zoneNames))
	written := false
	for i := 0; i < len(sortedNames); i++ {
		for k := 0; k < len(zoneNames); k++ {
			if zoneNames[k] == sortedNames[i] {
				wrote, failure := runToken.WriteRRsets(zoneNames[k], current[k], planned[k])
				if failure != "" {
					return nil, written, failure
				}
				written = written || wrote
			}
		}
	}
	return zones, written, ""
}
