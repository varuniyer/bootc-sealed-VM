// Package desec writes DNS through a deSEC token that a run creates for itself, whose policies deny
// every RRset except the ones the run writes. The operator's token-management token only manages
// the run's token and its policies.
package desec

import (
	"commands"
	"slices"
	"strconv"
	"strings"
	"vm-resources/machine"
	"vm-resources/text"
)

// RRset is one RRset in a deSEC zone, named by its subname below the zone.
type RRset struct {
	Subname string
	Type    string
	Records []string
}

// RunToken is a token that one run creates and deletes.
type RunToken struct {
	api                  string
	tokenManagementToken string
	id                   string
	token                string
}

// rrsetPolicy is a token's RRset policy. A field whose Has flag is false matches every value, and
// the policy with no Has flag set is the token's default policy.
type rrsetPolicy struct {
	Domain     string
	Subname    string
	Type       string
	HasDomain  bool
	HasSubname bool
	HasType    bool
	PermWrite  bool
}

// TokenScope is what a long-lived token may do: the addresses it is accepted from and its RRset
// policies. A scope without subnets leaves deSEC's default, every address.
type TokenScope struct {
	AllowedSubnets []string
	Policies       []rrsetPolicy
}

type listedToken struct {
	ID             string
	Name           string
	AllowedSubnets []string
}

// call sends one request authorized by token, with body as its JSON payload unless body is empty,
// and returns a successful response's content. deSEC answers a request over a rate limit with 429
// and the seconds to wait, after which call sends it again. A detached call ends at deadline.
func call(method, requestURL, token, body string, detached bool, deadline int) (string, string) {
	for {
		timeout := 0
		if detached {
			timeout = deadline - machine.Now()
		}
		status, retryAfter, content, failure := machine.DesecSend(method, requestURL, token, body, detached, timeout)
		if failure != "" {
			return "", failure
		}
		if status >= 200 && status <= 299 {
			return content, ""
		}
		refusal := "deSEC " + method + " " + requestURL + ": " + strconv.Itoa(status) + ": " + content
		wait, err := strconv.Atoi(retryAfter)
		if status != 429 || err != nil || wait < 1 || len(retryAfter) > 18 || retryAfter[0] < '0' || retryAfter[0] > '9' {
			return "", refusal
		}
		if detached && deadline-machine.Now() < wait {
			return "", refusal
		}
		if !machine.Pause(wait, detached) {
			return "", text.JoinFailures(refusal, text.Interrupted)
		}
	}
}

// malformed returns the failure of a successful response to method and requestURL whose JSON has
// another shape than the call reads.
func malformed(method, requestURL string) string {
	return "deSEC " + method + " " + requestURL + ": the response holds no JSON of the shape the call reads"
}

// isNull reports whether the value at s[i] is null, which a reader takes as an empty list, an empty
// string, or false, as encoding/json does.
func isNull(s string, i int) bool {
	return i < len(s) && s[i] == 'n'
}

// documentItems returns where each item of the array that content holds whole starts, and none
// when content holds null.
func documentItems(content string) ([]int, bool) {
	var none []int
	start, ok := commands.DocumentStart(content)
	if !ok {
		return none, false
	}
	if isNull(content, start) {
		return none, true
	}
	return commands.ItemStarts(content, start)
}

// memberStrings returns the texts of the array of strings of key's last entry, and none when no
// entry has key.
func memberStrings(s string, entries []commands.Entry, key string) ([]string, bool) {
	var texts []string
	start, found := commands.EntryStart(entries, key)
	if !found || isNull(s, start) {
		return texts, true
	}
	starts, ok := commands.ItemStarts(s, start)
	if !ok {
		return texts, false
	}
	for _, itemStart := range starts {
		item := ""
		ok := true
		if !isNull(s, itemStart) {
			item, ok = commands.StringAt(s, itemStart)
		}
		if !ok {
			return texts, false
		}
		texts = append(texts, item)
	}
	return texts, true
}

// memberOptional returns the text of the string of key's last entry and true, and false when no
// entry has key or the entry holds null.
func memberOptional(s string, entries []commands.Entry, key string) (string, bool, bool) {
	start, found := commands.EntryStart(entries, key)
	if !found || isNull(s, start) {
		return "", false, true
	}
	value, ok := commands.StringAt(s, start)
	return value, true, ok
}

func appendStrings(out []byte, texts []string) []byte {
	out = append(out, '[')
	for i, item := range texts {
		if i > 0 {
			out = append(out, ',')
		}
		out = commands.AppendQuoted(out, item)
	}
	return append(out, ']')
}

// appendOptional appends value as a JSON string when present is true, and null otherwise.
func appendOptional(out []byte, value string, present bool) []byte {
	if !present {
		return append(out, "null"...)
	}
	return commands.AppendQuoted(out, value)
}

// fetchTokens returns deSEC's listing of the account's tokens.
func fetchTokens(api, tokenManagementToken string) ([]listedToken, string) {
	var tokens []listedToken
	content, failure := call("GET", api+tokensPath, tokenManagementToken, "", false, 0)
	if failure != "" {
		return tokens, failure
	}
	starts, ok := documentItems(content)
	if !ok {
		return tokens, malformed("GET", api+tokensPath)
	}
	for _, itemStart := range starts {
		entries, ok1 := commands.ObjectEntries(content, itemStart)
		id, ok2 := commands.EntryString(content, entries, "id")
		name, ok3 := commands.EntryString(content, entries, "name")
		subnets, ok4 := memberStrings(content, entries, "allowed_subnets")
		if !ok1 || !ok2 || !ok3 || !ok4 {
			return tokens, malformed("GET", api+tokensPath)
		}
		tokens = append(tokens, listedToken{ID: id, Name: name, AllowedSubnets: subnets})
	}
	return tokens, ""
}

func DeleteTokensNamed(api, tokenManagementToken, name string) string {
	tokens, failure := fetchTokens(api, tokenManagementToken)
	if failure != "" {
		return failure
	}
	for _, token := range tokens {
		if token.Name == name {
			_, failure := call("DELETE", api+tokensPath+token.ID+"/", tokenManagementToken, "", false, 0)
			if failure != "" {
				return failure
			}
		}
	}
	return ""
}

// policyField returns value for policyKey, or a zero byte, which no name in deSEC holds, when
// present is false.
func policyField(value string, present bool) string {
	if !present {
		return "\x00"
	}
	return value
}

// policyKey orders policies for comparison, since deSEC lists them in no fixed order.
func policyKey(policy rrsetPolicy) string {
	return policyField(policy.Domain, policy.HasDomain) + "\x01" + policyField(policy.Subname, policy.HasSubname) + "\x01" +
		policyField(policy.Type, policy.HasType) + "\x01" + strconv.FormatBool(policy.PermWrite)
}

// sortPolicies returns policies in the order of their keys' bytes and leaves policies unchanged.
// The default policy's key comes first while every other policy names a domain that starts with a
// byte above NUL.
func sortPolicies(policies []rrsetPolicy) []rrsetPolicy {
	sorted := slices.Clone(policies)
	slices.SortStableFunc(sorted, func(a, b rrsetPolicy) int { return strings.Compare(policyKey(a), policyKey(b)) })
	return sorted
}

// sameSorted reports whether a and b hold the same texts once each is sorted.
func sameSorted(a, b []string) bool {
	return slices.Equal(slices.Sorted(slices.Values(a)), slices.Sorted(slices.Values(b)))
}

func (runToken RunToken) addPolicy(policy rrsetPolicy) string {
	body := appendOptional(append([]byte{}, `{"domain":`...), policy.Domain, policy.HasDomain)
	body = appendOptional(append(body, `,"subname":`...), policy.Subname, policy.HasSubname)
	body = appendOptional(append(body, `,"type":`...), policy.Type, policy.HasType)
	body = append(body, `,"perm_write":`+strconv.FormatBool(policy.PermWrite)+`}`...)
	_, failure := call("POST", runToken.api+tokensPath+runToken.id+"/policies/rrsets/", runToken.tokenManagementToken, string(body), false, 0)
	return failure
}

const tokensPath = "/auth/tokens/"

// createToken replaces every token named name with one of scope and no account permission, which
// ends four hours after its creation when expires is set, and deletes the new token when a policy fails. The
// default policy goes first, since deSEC takes an RRset's policy only once a token has its default.
func createToken(api, tokenManagementToken, name string, expires bool, scope TokenScope) (RunToken, string) {
	failure := DeleteTokensNamed(api, tokenManagementToken, name)
	if failure != "" {
		return RunToken{}, failure
	}
	body := append([]byte{}, '{')
	if len(scope.AllowedSubnets) > 0 {
		body = append(appendStrings(append(body, `"allowed_subnets":`...), scope.AllowedSubnets), ',')
	}
	if expires {
		// deSEC stops accepting a run token at this age, so one that a killed run left ends by itself.
		// It outlasts provision's wait for a build, whose instance powers off after three hours.
		body = append(commands.AppendQuoted(append(body, `"max_age":`...), "04:00:00"), ',')
	}
	body = commands.AppendQuoted(append(body, `"name":`...), name)
	body = append(body, `,"perm_create_domain":false,"perm_delete_domain":false,"perm_manage_tokens":false}`...)
	content, failure := call("POST", api+tokensPath, tokenManagementToken, string(body), false, 0)
	if failure != "" {
		return RunToken{}, failure
	}
	start, ok1 := commands.DocumentStart(content)
	entries, ok2 := commands.ObjectEntries(content, start)
	id, ok3 := commands.EntryString(content, entries, "id")
	secret, ok4 := commands.EntryString(content, entries, "token")
	if !ok1 || !ok2 || !ok3 || !ok4 {
		return RunToken{}, malformed("POST", api+tokensPath)
	}
	runToken := RunToken{api: api, tokenManagementToken: tokenManagementToken, id: id, token: secret}
	for _, policy := range sortPolicies(scope.Policies) {
		failure := runToken.addPolicy(policy)
		if failure != "" {
			return RunToken{}, text.JoinFailures(failure, runToken.Delete())
		}
	}
	return runToken, ""
}

// CreateRunToken replaces every token named name, which a stopped run left, with one
// whose default policy denies every RRset. The policy is in place before it returns, because deSEC
// lets a token without policies write every RRset.
func CreateRunToken(api, tokenManagementToken, name string) (RunToken, string) {
	return createToken(api, tokenManagementToken, name, true, TokenScope{Policies: []rrsetPolicy{{}}})
}

// Delete deletes the run's token. A run defers it after CreateRunToken, and it runs whatever signal
// arrives, under a deadline of 90 seconds, which covers the minute that deSEC's limit of 50 token
// requests a minute can make a request wait.
func (runToken RunToken) Delete() string {
	_, failure := call("DELETE", runToken.api+tokensPath+runToken.id+"/", runToken.tokenManagementToken, "", true, machine.Now()+90)
	return failure
}

// FetchZones returns the names of the account's deSEC zones.
func (runToken RunToken) FetchZones() ([]string, string) {
	var names []string
	content, failure := call("GET", runToken.api+"/domains/", runToken.token, "", false, 0)
	if failure != "" {
		return names, failure
	}
	starts, ok := documentItems(content)
	if !ok {
		return names, malformed("GET", runToken.api+"/domains/")
	}
	for _, itemStart := range starts {
		entries, ok1 := commands.ObjectEntries(content, itemStart)
		name, ok2 := commands.EntryString(content, entries, "name")
		if !ok1 || !ok2 {
			return names, malformed("GET", runToken.api+"/domains/")
		}
		names = append(names, name)
	}
	return names, ""
}

// ZoneOf returns the zone of zones that holds name: the longest zone that name equals or
// ends in below a dot, which is the zone deSEC's owns_qname query names.
func ZoneOf(zones []string, name string) (string, string) {
	holder := ""
	for _, zone := range zones {
		if (name == zone || strings.HasSuffix(name, "."+zone)) && len(zone) > len(holder) {
			holder = zone
		}
	}
	if holder == "" {
		return "", "no deSEC zone holds " + name
	}
	return holder, ""
}

// Subname returns the part of name below zone, which names an RRset within zone, and is empty for
// the zone's apex.
func Subname(name, zone string) string {
	return strings.TrimSuffix(strings.TrimSuffix(name, zone), ".")
}

// FetchRRsets returns every RRset of zone in one request, which keeps a run inside deSEC's limit of
// 10 reads a second. Every token may read every RRset, and deSEC lists up to 500 RRsets unpaginated.
func (runToken RunToken) FetchRRsets(zone string) ([]RRset, string) {
	var rrsets []RRset
	requestURL := runToken.api + "/domains/" + zone + "/rrsets/"
	content, failure := call("GET", requestURL, runToken.token, "", false, 0)
	if failure != "" {
		return rrsets, failure
	}
	starts, ok := documentItems(content)
	if !ok {
		return rrsets, malformed("GET", requestURL)
	}
	for _, itemStart := range starts {
		entries, ok1 := commands.ObjectEntries(content, itemStart)
		subname, ok2 := commands.EntryString(content, entries, "subname")
		qtype, ok3 := commands.EntryString(content, entries, "type")
		records, ok4 := memberStrings(content, entries, "records")
		if !ok1 || !ok2 || !ok3 || !ok4 {
			return rrsets, malformed("GET", requestURL)
		}
		rrsets = append(rrsets, RRset{Subname: subname, Type: qtype, Records: records})
	}
	return rrsets, ""
}

// Records returns a copy of the records of the RRset of subname and qtype in rrsets, none while
// rrsets lacks it.
func Records(rrsets []RRset, subname, qtype string) []string {
	var records []string
	for _, rrset := range rrsets {
		if rrset.Subname == subname && rrset.Type == qtype {
			records = append(records, rrset.Records...)
		}
	}
	return records
}

// WriteRRsets adds a write policy for each RRset of rrsets whose records differ from current, the
// RRsets FetchRRsets returned for zone, and writes them in one atomic PATCH with a TTL of an hour,
// which deletes an RRset given no records. It reports whether it wrote any.
func (runToken RunToken) WriteRRsets(zone string, current, rrsets []RRset) (bool, string) {
	payload := append([]byte{}, '[')
	written := 0
	for _, rrset := range rrsets {
		if !sameSorted(Records(current, rrset.Subname, rrset.Type), rrset.Records) {
			failure := runToken.addPolicy(rrsetPolicy{Domain: zone, Subname: rrset.Subname, Type: rrset.Type, HasDomain: true, HasSubname: true, HasType: true, PermWrite: true})
			if failure != "" {
				return false, failure
			}
			if written > 0 {
				payload = append(payload, ',')
			}
			payload = commands.AppendQuoted(append(payload, `{"subname":`...), rrset.Subname)
			payload = commands.AppendQuoted(append(payload, `,"type":`...), rrset.Type)
			payload = appendStrings(append(payload, `,"records":`...), rrset.Records)
			payload = append(payload, `,"ttl":3600}`...)
			written++
		}
	}
	if written == 0 {
		return false, ""
	}
	_, failure := call("PATCH", runToken.api+"/domains/"+zone+"/rrsets/", runToken.token, string(append(payload, ']')), false, 0)
	return true, failure
}

// WriterScope returns the scope of a token accepted from subnet alone that writes the RRsets of zone
// that writable names by subname and type, and denies every other RRset.
func WriterScope(zone, subnet string, writable ...RRset) TokenScope {
	policies := []rrsetPolicy{{}}
	for _, rrset := range writable {
		policies = append(policies, rrsetPolicy{Domain: zone, Subname: rrset.Subname, Type: rrset.Type, HasDomain: true, HasSubname: true, HasType: true, PermWrite: true})
	}
	return TokenScope{AllowedSubnets: []string{subnet}, Policies: policies}
}

// Equal reports whether two scopes admit the same subnets and hold the same policies.
func (scope TokenScope) Equal(other TokenScope) bool {
	return sameSorted(scope.AllowedSubnets, other.AllowedSubnets) &&
		slices.EqualFunc(sortPolicies(scope.Policies), sortPolicies(other.Policies), func(a, b rrsetPolicy) bool { return policyKey(a) == policyKey(b) })
}

// FetchTokenScope returns the scope of the token id, and false while deSEC holds no such
// token.
func FetchTokenScope(api, tokenManagementToken, id string) (TokenScope, bool, string) {
	tokens, failure := fetchTokens(api, tokenManagementToken)
	if failure != "" {
		return TokenScope{}, false, failure
	}
	index := slices.IndexFunc(tokens, func(token listedToken) bool { return token.ID == id })
	if index < 0 {
		return TokenScope{}, false, ""
	}
	requestURL := api + tokensPath + id + "/policies/rrsets/"
	content, failure := call("GET", requestURL, tokenManagementToken, "", false, 0)
	if failure != "" {
		return TokenScope{}, false, failure
	}
	starts, ok := documentItems(content)
	if !ok {
		return TokenScope{}, false, malformed("GET", requestURL)
	}
	scope := TokenScope{AllowedSubnets: tokens[index].AllowedSubnets}
	for _, itemStart := range starts {
		entries, ok1 := commands.ObjectEntries(content, itemStart)
		domain, hasDomain, ok2 := memberOptional(content, entries, "domain")
		subname, hasSubname, ok3 := memberOptional(content, entries, "subname")
		qtype, hasType, ok4 := memberOptional(content, entries, "type")
		permWrite := false
		ok5 := true
		start, found := commands.EntryStart(entries, "perm_write")
		if found && !isNull(content, start) {
			value, read := commands.ReadScalar(content, start)
			permWrite = value.Kind == 't'
			ok5 = read && (value.Kind == 't' || value.Kind == 'f')
		}
		if !ok1 || !ok2 || !ok3 || !ok4 || !ok5 {
			return TokenScope{}, false, malformed("GET", requestURL)
		}
		scope.Policies = append(scope.Policies, rrsetPolicy{Domain: domain, Subname: subname, Type: qtype, HasDomain: hasDomain, HasSubname: hasSubname, HasType: hasType, PermWrite: permWrite})
	}
	return scope, true, ""
}

// CreateScopedToken replaces every token named name with one of scope, and returns its ID
// and secret.
func CreateScopedToken(api, tokenManagementToken, name string, scope TokenScope) (string, string, string) {
	created, failure := createToken(api, tokenManagementToken, name, false, scope)
	if failure != "" {
		return "", "", failure
	}
	return created.id, created.token, ""
}
