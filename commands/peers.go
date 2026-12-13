package commands

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// Peer is a device or a job. A string that the source lacks, or holds in another form, is empty.
type Peer struct {
	Name         string
	PublicKey    string
	PresharedKey string
	Address      string
}

// ParseInteger returns the value of the number literal that ReadScalar accepted, when that value
// is an integer from 0 to 999999999999999999. The value is the number's, as RFC 8259 reads it, so
// 5, 5.0, 5e0, and 50e-1 each write 5.
func ParseInteger(literal string) (int, bool) {
	// appendNumber spells an integer of that range with its digits alone, and any other value with a
	// sign, a point, or an exponent.
	spelling := string(appendNumber(nil, literal))
	if !countText.MatchString(spelling) {
		return 0, false
	}
	n, err := strconv.Atoi(spelling)
	return n, err == nil
}

// wireguardKey is a WireGuard key in base64: 43 characters and '='. The 43rd carries the key's last
// 4 bits, so the low 2 of its 6 bits are zero.
var wireguardKey = regexp.MustCompile(`\A[A-Za-z0-9+/]{42}[AEIMQUYcgkosw048]=\z`)

// IsWireguardKey reports whether k is a WireGuard key in base64.
func IsWireguardKey(k string) bool {
	return wireguardKey.MatchString(k)
}

// text returns a string's text, and "" for every other value, which no check of a key or an
// address passes.
func text(value Value) string {
	if value.Kind == '"' {
		return value.Text
	}
	return ""
}

// nameText returns the part of a job's name that value gives. For a number it is the decimal
// digits of its value when that is an integer from 0 to 999999999999999999, for a string its JSON
// string, and for an array, an object, or any other number a question mark.
func nameText(value Value) string {
	switch value.Kind {
	case '0':
		if n, ok := ParseInteger(value.Text); ok {
			return strconv.Itoa(n)
		}
		return "?"
	case '"':
		return quote(value.Text)
	case 'n':
		return "null"
	case 't':
		return "true"
	case 'f':
		return "false"
	}
	return "?"
}

// readRecordDocument returns the members of the object that is s's one value. A null and a text without
// a value give no member.
func readRecordDocument(s string) ([]Member, bool) {
	if strings.Trim(s, " \t\n\r") == "" {
		return nil, true
	}
	start, ok := DocumentStart(s)
	if !ok {
		return nil, false
	}
	return readRecord(s, start)
}

// validPeer reports whether wg can take p. A malformed key stops wg for every peer, and every
// peer needs a preshared key, which keeps a recorded handshake secret from a quantum computer
// that breaks X25519.
func validPeer(p Peer) bool {
	return IsWireguardKey(p.PublicKey) && IsWireguardKey(p.PresharedKey) && p.Address != ""
}

// holds reports whether a peer of peers holds the public key k.
func holds(peers []Peer, k string) bool {
	return slices.ContainsFunc(peers, func(peer Peer) bool { return peer.PublicKey == k })
}

// selectPeers returns the peers wg0 takes: each valid device, then each valid job whose public
// key no device and no other job holds. A key that two peers hold gives one peer both addresses,
// so the sync skips such a job, and a device keeps its key.
func selectPeers(devices []Peer, jobs []Peer) []Peer {
	var applied []Peer
	for _, device := range devices {
		if validPeer(device) {
			applied = append(applied, device)
		}
	}
	for i, job := range jobs {
		if validPeer(job) && !holds(devices, job.PublicKey) && !holds(jobs[:i], job.PublicKey) && !holds(jobs[i+1:], job.PublicKey) {
			applied = append(applied, job)
		}
	}
	return applied
}

// appendSkipped appends the name of each peer of peers whose name no applied peer has.
func appendSkipped(names []string, peers []Peer, applied []Peer) []string {
	for _, peer := range peers {
		if !slices.ContainsFunc(applied, func(a Peer) bool { return a.Name == peer.Name }) {
			names = append(names, peer.Name)
		}
	}
	return names
}

// configuration returns wg0's configuration for the applied peers. wg syncconf replaces the
// interface's key and port as well as its peers, so the configuration states all three.
func configuration(privateKey string, port string, applied []Peer) string {
	var out strings.Builder
	out.WriteString("[Interface]\nPrivateKey = " + privateKey + "\nListenPort = " + port + "\n")
	for _, peer := range applied {
		out.WriteString("[Peer]\nPublicKey = " + peer.PublicKey + "\nPresharedKey = " + peer.PresharedKey +
			"\nAllowedIPs = " + peer.Address + "/32\n")
	}
	return out.String()
}
