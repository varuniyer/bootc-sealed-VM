package commands

import (
	"math/big"
	"math/rand"
	"slices"
	"strconv"
	"strings"
	"testing"
)

func TestParseIntegerAgreesWithExactArithmetic(t *testing.T) {
	random := rand.New(rand.NewSource(4))
	limit := new(big.Rat).SetInt64(maxCount)
	accepted := 0
	for n := 0; n < 100000; n++ {
		whole := "0"
		if random.Intn(8) != 0 {
			whole = string(byte('1'+random.Intn(9))) + randomDigits(random, random.Intn(20))
		}
		fraction := ""
		if random.Intn(3) == 0 {
			fraction = randomDigits(random, 1+random.Intn(4)) + strings.Repeat("0", random.Intn(3))
		}
		exponent := ""
		if random.Intn(3) == 0 {
			exponent = []string{"e", "E"}[random.Intn(2)] + []string{"", "+", "-"}[random.Intn(3)] + strconv.Itoa(random.Intn(25))
		}
		literal := whole
		if random.Intn(10) == 0 {
			literal = "-" + literal
		}
		if fraction != "" {
			literal += "." + fraction
		}
		literal += exponent
		value, ok := new(big.Rat).SetString(literal)
		if !ok {
			t.Fatalf("test bug: %q is not a number", literal)
		}
		want := value.IsInt() && value.Sign() >= 0 && value.Cmp(limit) <= 0
		got, gotOK := ParseInteger(literal)
		if gotOK != want || (want && big.NewRat(int64(got), 1).Cmp(value) != 0) {
			t.Fatalf("ParseInteger(%q) = %d, %v, but the value is %s", literal, got, gotOK, value.RatString())
		}
		if want {
			accepted++
		}
	}
	if accepted < 5000 {
		t.Errorf("only %d generated numbers were accepted", accepted)
	}
	for literal, want := range map[string]int{"5": 5, "5.0": 5, "5e0": 5, "50e-1": 5, "-0": 0, "0e5": 0, "999999999999999999": maxCount, "0.5e1": 5} {
		if got, ok := ParseInteger(literal); !ok || got != want {
			t.Errorf("ParseInteger(%q) = %d, %v, want %d", literal, got, ok, want)
		}
	}
	for _, literal := range []string{"1000000000000000000", "-1", "0.5", "1e18", "5e-1", "1e400", "1E+19"} {
		if _, ok := ParseInteger(literal); ok {
			t.Errorf("ParseInteger accepted %q", literal)
		}
	}
}

func TestMatchingValue(t *testing.T) {
	policy := "version: STSv1\nmode: enforce\nmx: mail.example.org\nmax_age: 86400"
	cases := []struct {
		patternName string
		text        string
		value       string
		accept      bool
	}{
		{"hostname", "example.org", "example.org", true},
		{"hostname", "example.org\n\n", "example.org", true},
		{"hostname", "exa\x00mple.org", "example.org", true},
		{"hostname", "a-b.c-d.example.org", "a-b.c-d.example.org", true},
		{"hostname", "example", "example", false},
		{"hostname", "-a.org", "-a.org", false},
		{"hostname", "a-.org", "a-.org", false},
		{"hostname", "a..org", "a..org", false},
		{"hostname", "a.org.", "a.org.", false},
		{"hostname", "a b.org", "a b.org", false},
		{"hostname", "a.org\nb.org", "a.org\nb.org", false},
		{"hostname", "", "", false},
		{"hostname", "ü.org", "ü.org", false},
		{"email-address", "a.b+c@example.org", "a.b+c@example.org", true},
		{"email-address", "@example.org", "@example.org", false},
		{"email-address", "a@example", "a@example", false},
		{"email-address", "a b@example.org", "a b@example.org", false},
		{"hostname-list", "a.org, b.org, c.org", "a.org, b.org, c.org", true},
		{"hostname-list", "a.org,b.org", "a.org,b.org", false},
		{"hostname-list", "a.org,  b.org", "a.org,  b.org", false},
		{"hostname-list", "a.org, ", "a.org, ", false},
		{"hostname-list", "", "", false},
		{"mail-alias-domains", ",", ",", true},
		{"mail-alias-domains", "a.org, b.org", "a.org, b.org", true},
		{"mail-alias-domains", ",,", ",,", false},
		{"mail-alias-domains", "", "", false},
		{"mta-sts-policy", policy + "\n", policy, true},
		{"mta-sts-policy", strings.Replace(policy, "enforce", "testing", 1), strings.Replace(policy, "enforce", "testing", 1), true},
		{"mta-sts-policy", strings.Replace(policy, "enforce", "none", 1), strings.Replace(policy, "enforce", "none", 1), true},
		{"mta-sts-policy", strings.Replace(policy, "enforce", "maybe", 1), strings.Replace(policy, "enforce", "maybe", 1), false},
		{"mta-sts-policy", strings.Replace(policy, "86400", "", 1), strings.Replace(policy, "86400", "", 1), false},
		{"mta-sts-policy", policy + "\nextra: 1", policy + "\nextra: 1", false},
		{"mta-sts-policy", "version: STSv1\nmode: enforce\nmx: mail.example.org\nmax_age: 1\n\nmx: evil.org", "version: STSv1\nmode: enforce\nmx: mail.example.org\nmax_age: 1\n\nmx: evil.org", false},
	}
	for _, c := range cases {
		pattern, known := ValuePattern(c.patternName)
		if !known {
			t.Fatalf("ValuePattern rejects the pattern name %q", c.patternName)
		}
		value, ok := MatchingValue(pattern, c.text)
		if value != c.value || ok != c.accept {
			t.Errorf("MatchingValue(%q, %q) = %q, %v, want %q, %v", c.patternName, c.text, value, ok, c.value, c.accept)
		}
	}
	if _, known := ValuePattern("unknown"); known {
		t.Error("ValuePattern knows an unknown pattern name")
	}
}

func TestIsSecretStoreKey(t *testing.T) {
	for key, want := range map[string]bool{"a": true, "A9": true, "mail-password-hash": true, "wireguard-preshared-key-laptop.1_x": true, "": false, ".hidden": false, "-a": false,
		"_a": false, "a/b": false, "../a": false, "a b": false, "a\n": false, "ü": false, "a\x00": false} {
		if IsSecretStoreKey(key) != want {
			t.Errorf("IsSecretStoreKey(%q) = %v, want %v", key, !want, want)
		}
	}
}

func TestSettingAssignments(t *testing.T) {
	cases := []struct {
		name string
		text string
		want string
		ok   bool
	}{
		{"strings", `{"A":"x","B_1":"it's"}`, "A='x'\nB_1='it'\\''s'\n", true},
		{"numbers", `{"A":5,"B":5.0,"C":50e-1,"D":0,"E":999999999999999999}`, "A='5'\nB='5'\nC='5'\nD='0'\nE='999999999999999999'\n", true},
		{"list", `{"A":["x","y z"],"B":[]}`, "A='x, y z'\nB=''\n", true},
		{"empty", `{}`, "", true},
		{"repeated name", `{"A":"1","A":"2"}`, "A='1'\nA='2'\n", true},
		{"newline in a string", `{"A":"x\ny"}`, "A='x\ny'\n", true},
		{"lowercase name", `{"a":"x"}`, "", false},
		{"name with a dash", `{"A-B":"x"}`, "", false},
		{"name with a leading digit", `{"1A":"x"}`, "", false},
		{"empty name", `{"":"x"}`, "", false},
		{"negative number", `{"A":-1}`, "", false},
		{"fraction", `{"A":0.5}`, "", false},
		{"too large", `{"A":1000000000000000000}`, "", false},
		{"exponent too large", `{"A":1e400}`, "", false},
		{"nested object", `{"A":{"B":"x"}}`, "", false},
		{"list of numbers", `{"A":[1]}`, "", false},
		{"true", `{"A":true}`, "", false},
		{"null", `{"A":null}`, "", false},
		{"not an object", `["x"]`, "", false},
		{"invalid JSON", `{"A":"x"`, "", false},
		{"trailing text", `{"A":"x"} x`, "", false},
		{"invalid UTF-8", "{\"A\":\"\xff\"}", "", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, ok := SettingAssignments(c.text)
			if ok != c.ok || (ok && got != c.want) {
				t.Errorf("SettingAssignments(%q) = %q, %v, want %q, %v", c.text, got, ok, c.want, c.ok)
			}
		})
	}
}

func TestMemberText(t *testing.T) {
	cases := []struct {
		text string
		key  string
		want string
		ok   bool
	}{
		{`{"a":"x"}`, "a", "x\n", true},
		{`{"a":"x","a":"y"}`, "a", "y\n", true},
		{`{"a":"x\ny"}`, "a", "x\ny\n", true},
		{`{"a":1}`, "a", "", false},
		{`{"a":null}`, "a", "", false},
		{`{"b":"x"}`, "a", "", false},
		{`["a"]`, "a", "", false},
		{`{"a":"x"`, "a", "", false},
	}
	for _, c := range cases {
		got, ok := MemberText(c.text, c.key)
		if ok != c.ok || (ok && got != c.want) {
			t.Errorf("MemberText(%q, %q) = %q, %v", c.text, c.key, got, ok)
		}
	}
}

func TestRawhideRelease(t *testing.T) {
	release := func(prefix string, branch string, version string) string {
		return `{"id_prefix":"` + prefix + `","branch":"` + branch + `","version":` + version + `}`
	}
	list := func(items ...string) string { return `{"releases":[` + strings.Join(items, ",") + `]}` }
	cases := []struct {
		name string
		text string
		want string
		ok   bool
	}{
		{"one", list(release("FEDORA", "rawhide", `"46"`)), "46\n", true},
		{"largest", list(release("FEDORA", "rawhide", `"9"`), release("FEDORA", "rawhide", `"46"`), release("FEDORA", "rawhide", `"45"`)), "46\n", true},
		{"others ignored", list(release("FEDORA-EPEL", "rawhide", `"99"`), release("FEDORA", "f45", `"98"`), release("FEDORA", "rawhide", `"46"`)), "46\n", true},
		{"none", list(release("FEDORA", "f45", `"45"`)), "", false},
		{"empty list", list(), "", false},
		{"number version", list(release("FEDORA", "rawhide", `46`)), "", false},
		{"leading plus", list(release("FEDORA", "rawhide", `"+46"`)), "", false},
		{"eighteen digits", list(release("FEDORA", "rawhide", `"999999999999999999"`)), "999999999999999999\n", true},
		{"nineteen digits", list(release("FEDORA", "rawhide", `"1000000000000000000"`)), "", false},
		{"not digits", list(release("FEDORA", "rawhide", `"46a"`)), "", false},
		{"empty version", list(release("FEDORA", "rawhide", `""`)), "", false},
		{"item is no object", `{"releases":[1]}`, "", false},
		{"no releases", `{}`, "", false},
		{"releases no array", `{"releases":{}}`, "", false},
		{"not JSON", `{"releases":[`, "", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, ok := RawhideRelease(c.text)
			if ok != c.ok || (ok && got != c.want) {
				t.Errorf("RawhideRelease = %q, %v", got, ok)
			}
		})
	}
}

func TestPcrPolicyDigestAndSignature(t *testing.T) {
	policy := `{"sha256": [ {"pcrs": [11], "pkey": "KEY", "pol": "ab12cd", "sig": "OLD"}, {"pcrs":[12], "pol":"zz", "sig":"KEEP"} ], "sha1": []}`
	if got, ok := PcrPolicyDigest(`{"sha256":[{"pcrs":[11],"pol":"ab12cd","sig":"OLD"}]}`); !ok || got != "AB12CD" {
		t.Errorf("PcrPolicyDigest = %q, %v", got, ok)
	}
	for _, text := range []string{`{}`, `{"sha256":[]}`, `{"sha256":[{"pol":"a"},{"pol":"b"}]}`, `{"sha256":[{}]}`, `{"sha256":[{"pol":1}]}`, `{"sha256":{}}`, `[`} {
		if _, ok := PcrPolicyDigest(text); ok {
			t.Errorf("PcrPolicyDigest accepted %q", text)
		}
	}
	// Only the first item's sig changes, and every other member keeps its place and its value.
	got, ok := PcrSignature(policy, "c2ln+/=")
	want := `{"sha256":[{"pcrs":[11],"pkey":"KEY","pol":"ab12cd","sig":"c2ln+/="},{"pcrs":[12],"pol":"zz","sig":"KEEP"}],"sha1":[]}` + "\n"
	if !ok || got != want {
		t.Errorf("PcrSignature = %q, %v, want %q", got, ok, want)
	}
	if got, ok := PcrSignature(`{"sha256":[{"pol":"x"}]}`, `a"b`); !ok || got != `{"sha256":[{"pol":"x","sig":"a\"b"}]}`+"\n" {
		t.Errorf("a signature with a quote gives %q, %v", got, ok)
	}
	for _, c := range []struct{ policy, signature string }{{`{"sha256":[]}`, "x"}, {`{"sha256":{}}`, "x"}, {`{}`, "x"}, {`{"sha256":[{"pol":"x"}]}`, "a\nb"}, {`{"sha256":[{"pol":"x"}]}`, "é"}, {`[1]`, "x"}, {`{"sha256":[{`, "x"}} {
		if _, ok := PcrSignature(c.policy, c.signature); ok {
			t.Errorf("PcrSignature accepted %q with %q", c.policy, c.signature)
		}
	}
}

func TestAttestationBundles(t *testing.T) {
	answer := `{"attestations":[{"bundle":{"a": 1, "b":[1, 2.50]},"x":1},{"bundle":"s\u00e9"}]}`
	got, ok := AttestationBundles(answer)
	if !ok || got != `{"a":1,"b":[1,2.5]}`+"\n"+`"sé"`+"\n" {
		t.Errorf("AttestationBundles = %q, %v", got, ok)
	}
	if got, ok := AttestationBundles(`{"attestations":[]}`); !ok || got != "" {
		t.Errorf("no attestations gives %q, %v", got, ok)
	}
	for _, text := range []string{`{}`, `{"attestations":{}}`, `{"attestations":[{}]}`, `{"attestations":[1]}`, `{"attestations":[{"bundle":`, `[]`} {
		if _, ok := AttestationBundles(text); ok {
			t.Errorf("AttestationBundles accepted %q", text)
		}
	}
}

func TestAwsCredentials(t *testing.T) {
	answer := `{"Code":"Success","AccessKeyId":"AKIA","SecretAccessKey":"s3cr+/t","Token":"tok=="}`
	want := "user = \"AKIA:s3cr+/t\"\nheader = \"X-Amz-Security-Token: tok==\"\n"
	if got, ok := AwsCredentials(answer); !ok || got != want {
		t.Errorf("AwsCredentials = %q, %v", got, ok)
	}
	for _, field := range []string{"AccessKeyId", "SecretAccessKey", "Token"} {
		for _, bad := range []string{`"a\"b"`, `"a\\b"`, `"a\nb"`, `"a\u0000b"`, `"é"`, `1`, `null`} {
			text := strings.Replace(answer, `"`+field+`":"`, `"`+field+`":`+bad+`,"Ignored":"`, 1)
			if _, ok := AwsCredentials(text); ok {
				t.Errorf("AwsCredentials accepted %s = %s", field, bad)
			}
		}
		missing := strings.Replace(answer, `"`+field+`"`, `"Other"`, 1)
		if _, ok := AwsCredentials(missing); ok {
			t.Errorf("AwsCredentials accepted an answer without %s", field)
		}
	}
	if _, ok := AwsCredentials(`[`); ok {
		t.Error("AwsCredentials accepted invalid JSON")
	}
}

func TestEcrAuth(t *testing.T) {
	answer := `{"authorizationData":[{"authorizationToken":"QUJD","proxyEndpoint":"https://123.dkr.ecr.us-east-2.amazonaws.com"},{"authorizationToken":"X","proxyEndpoint":"https://other"}]}`
	want := `{"auths":{"123.dkr.ecr.us-east-2.amazonaws.com":{"auth":"QUJD"}}}` + "\n"
	if got, ok := EcrAuth(answer); !ok || got != want {
		t.Errorf("EcrAuth = %q, %v", got, ok)
	}
	for _, text := range []string{`{}`, `{"authorizationData":[]}`, `{"authorizationData":{}}`, `{"authorizationData":[{}]}`, `{"authorizationData":[{"proxyEndpoint":"x"}]}`,
		`{"authorizationData":[{"authorizationToken":"x"}]}`, `{"authorizationData":[{"authorizationToken":1,"proxyEndpoint":"x"}]}`, `[`} {
		if _, ok := EcrAuth(text); ok {
			t.Errorf("EcrAuth accepted %q", text)
		}
	}
}

func TestFetchParameterOneKey(t *testing.T) {
	m := installFakeMachine(t)
	m.awsAnswers[`ssm AmazonSSM.GetParameter {"Name":"/bootc-vm/domain","WithDecryption":true}`] = `{"Parameter":{"Name":"/bootc-vm/domain","Value":"example.org\nline"}}`
	if !FetchParameter("domain") || m.stdout != "example.org\nline" {
		t.Errorf("stdout %q, logs %v, requests %v", m.stdout, m.logs, m.awsRequests)
	}
	for _, key := range []string{"a\nb", "é", "a\x00b"} {
		m := installFakeMachine(t)
		if FetchParameter(key) || len(m.awsRequests) != 0 {
			t.Errorf("FetchParameter accepted %q", key)
		}
	}
	for _, answer := range []string{`[`, `{}`, `{"Parameter":{}}`, `{"Parameter":{"Value":1}}`} {
		m := installFakeMachine(t)
		m.awsAnswers[`ssm AmazonSSM.GetParameter {"Name":"/bootc-vm/k","WithDecryption":true}`] = answer
		if FetchParameter("k") || m.stdout != "" {
			t.Errorf("FetchParameter accepted the answer %q", answer)
		}
	}
	m = installFakeMachine(t)
	if FetchParameter("k") {
		t.Error("FetchParameter succeeded when the call failed")
	}
}

func TestFetchParameterListsEveryPage(t *testing.T) {
	m := installFakeMachine(t)
	m.awsAnswers[`ssm AmazonSSM.GetParametersByPath {"Path":"/bootc-vm/"}`] = `{"Parameters":[{"Name":"/bootc-vm/b"},{"Name":"/bootc-vm/a"}],"NextToken":"t\"1"}`
	m.awsAnswers[`ssm AmazonSSM.GetParametersByPath {"Path":"/bootc-vm/","NextToken":"t\"1"}`] = `{"Parameters":[{"Name":"/bootc-vm/c"}],"NextToken":null}`
	if !FetchParameter("") || m.stdout != "b\na\nc\n" || len(m.awsRequests) != 2 {
		t.Errorf("stdout %q, requests %v, logs %v", m.stdout, m.awsRequests, m.logs)
	}
	bad := []string{`[`, `{}`, `{"Parameters":{}}`, `{"Parameters":[{}]}`, `{"Parameters":[],"NextToken":1}`}
	for _, page := range bad {
		m := installFakeMachine(t)
		m.awsAnswers[`ssm AmazonSSM.GetParametersByPath {"Path":"/bootc-vm/"}`] = page
		if FetchParameter("") || m.stdout != "" {
			t.Errorf("FetchParameter accepted the page %q", page)
		}
	}
	m = installFakeMachine(t)
	m.awsAnswers[`ssm AmazonSSM.GetParametersByPath {"Path":"/bootc-vm/"}`] = `{"Parameters":[]}`
	if !FetchParameter("") || m.stdout != "" {
		t.Errorf("an empty page gives %q", m.stdout)
	}
}

func TestStorePendingSecrets(t *testing.T) {
	m := installFakeMachine(t)
	if !StorePendingSecrets("/store", `{"mail-password-hash":"$2a$12$x","relay-password":"p\nq"}`) {
		t.Fatalf("logs %v", m.logs)
	}
	if m.files["/store/mail-password-hash"] != "$2a$12$x" || m.files["/store/relay-password"] != "p\nq" || len(m.files) != 2 {
		t.Errorf("files %v", m.files)
	}
	if !StorePendingSecrets("/store", `{}`) || len(m.files) != 2 {
		t.Error("an empty object changed the store")
	}
	const validKey, validSecret = "fixture-key", "first-secret"
	const validOpening = `{"` + validKey + `":"` + validSecret
	const validPrefix = validOpening + `"`
	cases := []struct {
		pending       string
		keysAndValues []string
	}{
		{validPrefix + `,"../x":"second-secret"}`, []string{"../x", "second-secret"}},
		{validPrefix + `,".hidden":"second-secret"}`, []string{".hidden", "second-secret"}},
		{validPrefix + `,"a/b":"second-secret"}`, []string{"a/b", "second-secret"}},
		{validPrefix + `,"bad-entry":2468}`, []string{"bad-entry", "2468"}},
		{validPrefix + `,"bad-entry":null}`, []string{"bad-entry", "null"}},
		{validPrefix + `,"bad-entry":["array-secret"]}`, []string{"bad-entry", "array-secret"}},
		{validPrefix + `,"":"second-secret"}`, []string{"second-secret"}},
		{`[]`, nil},
		{`"scalar-secret"`, []string{"scalar-secret"}},
		{`null`, nil},
		{validPrefix, nil},
		{validPrefix + `} trailing-text`, []string{"trailing-text"}},
		{validOpening + "\xff\"}", nil},
	}
	for _, c := range cases {
		m := installFakeMachine(t)
		if StorePendingSecrets("/store", c.pending) {
			t.Errorf("StorePendingSecrets accepted %q", c.pending)
		}
		if len(m.writes) != 0 {
			t.Errorf("%q wrote %v before it refused", c.pending, m.writes)
		}
		if len(m.logs) != 1 {
			t.Errorf("%q logged %q, want one refusal", c.pending, m.logs)
		}
		for _, line := range m.logs {
			for _, text := range append([]string{c.pending, validKey, validSecret}, c.keysAndValues...) {
				if strings.Contains(line, text) {
					t.Errorf("the message quotes %q from %q: %q", text, c.pending, line)
				}
			}
		}
	}
}

func TestDevicePresharedKeys(t *testing.T) {
	m := installFakeMachine(t)
	m.files["/store/wireguard-preshared-key-alice"] = testKey(20)
	m.files["/store/wireguard-preshared-key-bob"] = testKey(21)
	m.files["/store/wireguard-preshared-key-gone"] = testKey(22)
	m.files["/store/mail-password-hash"] = "keep"
	got, ok := DevicePresharedKeys("/store", `{"bob":{},"alice":{},"nokey":{}}`)
	want := `{"alice":"` + testKey(20) + `","bob":"` + testKey(21) + `"}` + "\n"
	if !ok || got != want {
		t.Errorf("DevicePresharedKeys = %q, %v, want %q", got, ok, want)
	}
	if _, exists := m.files["/store/wireguard-preshared-key-gone"]; exists {
		t.Error("the key of an unlisted device stayed")
	}
	if m.files["/store/mail-password-hash"] != "keep" || len(m.files) != 3 {
		t.Errorf("other files changed: %v", m.files)
	}
	if got, ok := DevicePresharedKeys("/store", `{}`); !ok || got != "{}\n" || len(m.files) != 1 {
		t.Errorf("no devices gives %q, %v, files %v", got, ok, m.files)
	}
	for _, devices := range []string{`[]`, `null`, `{`, ``} {
		m := installFakeMachine(t)
		m.files["/store/wireguard-preshared-key-alice"] = testKey(20)
		if _, ok := DevicePresharedKeys("/store", devices); ok {
			t.Errorf("DevicePresharedKeys accepted %q", devices)
		}
		if len(m.files) != 1 {
			t.Errorf("%q removed a key before it refused", devices)
		}
	}
	m = installFakeMachine(t)
	m.files["/store/wireguard-preshared-key-alice"] = "k\ney"
	if _, ok := DevicePresharedKeys("/store", `{"alice":{}}`); ok {
		t.Error("a preshared key that is no printable ASCII was accepted")
	}
}

func TestStalwartPlanIsOneValidOperationOnEachLine(t *testing.T) {
	plan, ok := StalwartPlan(true, "example.org", "a.org, b.org", "me@example.org", "sel", "user", "vm.example.org", "email-smtp.us-east-2.amazonaws.com", "AKIAIOSFODNN7EXAMPLE", "$2a$12$hash")
	if !ok {
		t.Fatal("StalwartPlan failed")
	}
	lines := strings.Split(strings.TrimSuffix(plan, "\n"), "\n")
	for i, line := range lines {
		if operation, ok := MemberText(line, "@type"); !ok || !slices.Contains([]string{"upsert", "update", "reconcile", "create"}, strings.TrimSuffix(operation, "\n")) {
			t.Errorf("line %d is no operation: %q", i, line)
		}
		if _, ok := MemberText(line, "object"); !ok {
			t.Errorf("line %d names no object: %q", i, line)
		}
	}
	for _, want := range []string{`"object":"AcmeProvider"`, `"contact":{"me@example.org":true}`, `"vm.example.org":true`, `"a.org":true,"b.org":true`, `"catchAllAddress":"user@example.org"`,
		`"secret":"$2a$12$hash"`, `"selector":"sel"`, `"username":"AKIAIOSFODNN7EXAMPLE"`, `"host":"email-smtp.us-east-2.amazonaws.com"`, `"mail.example.org"`, `"authBanPeriod":3600000`, `"maxDiskQuota":42949672960`, `"size":5368709120`} {
		if !strings.Contains(plan, want) {
			t.Errorf("the plan lacks %s", want)
		}
	}
	// Without acme the plan makes no AcmeProvider and sets the certificate management to Manual.
	manual, _ := StalwartPlan(false, "example.org", "a.org, b.org", "me@example.org", "sel", "user", "vm.example.org", "email-smtp.us-east-2.amazonaws.com", "AKIAIOSFODNN7EXAMPLE", "$2a$12$hash")
	if strings.Contains(manual, "AcmeProvider") || !strings.Contains(manual, `"certificateManagement":{"@type":"Manual"}`) || strings.Contains(manual, "Automatic\",\"acmeProviderId") {
		t.Error("the plan without acme still names an AcmeProvider")
	}
	// An empty alias list and the "," that stands for it add no alias.
	for _, aliases := range []string{",", "", " , "} {
		plan, _ := StalwartPlan(false, "example.org", aliases, "me@example.org", "sel", "user", "vm.example.org", "email-smtp.us-east-2.amazonaws.com", "AKIAIOSFODNN7EXAMPLE", "h")
		if !strings.Contains(plan, `"aliases":{}`) {
			t.Errorf("aliases %q give a plan with aliases", aliases)
		}
	}
	for _, text := range []string{"a\nb", "é", "a\x00"} {
		for position := 0; position < 9; position++ {
			arguments := []string{"example.org", "a.org", "me@example.org", "sel", "user", "vm.example.org", "email-smtp.us-east-2.amazonaws.com", "AKIAIOSFODNN7EXAMPLE", "h"}
			arguments[position] = text
			if _, ok := StalwartPlan(false, arguments[0], arguments[1], arguments[2], arguments[3], arguments[4], arguments[5], arguments[6], arguments[7], arguments[8]); ok {
				t.Errorf("StalwartPlan accepted %q as argument %d", text, position)
			}
		}
	}
	// A value with a quote reaches the plan as one JSON string, so it opens no member.
	quoted, ok := StalwartPlan(false, "example.org", "a.org", "me@example.org", `s"el`, "user", "vm.example.org", "email-smtp.us-east-2.amazonaws.com", "AKIAIOSFODNN7EXAMPLE", `ha"sh`)
	if !ok || !strings.Contains(quoted, `"selector":"s\"el"`) || !strings.Contains(quoted, `"secret":"ha\"sh"`) {
		t.Errorf("quotes are not escaped: %v", ok)
	}
	for _, line := range strings.Split(strings.TrimSuffix(quoted, "\n"), "\n") {
		if _, ok := DocumentStart(line); !ok {
			t.Errorf("a line is no JSON value: %q", line)
		}
	}
}

func TestPlannedObjectsSkipsCreate(t *testing.T) {
	plan := `{"@type":"update","object":"A","value":{}}` + "\n" + `{"@type":"create","object":"B","value":{}}` + "\n" + `{"@type":"reconcile","object":"C","value":{}}`
	if got, ok := PlannedObjects(plan); !ok || got != "A\nC\n" {
		t.Errorf("PlannedObjects = %q, %v", got, ok)
	}
	for _, bad := range []string{`{"object":"A"}`, `{"@type":"update"}`, `{"@type":1,"object":"A"}`, `{`, `[]`} {
		if _, ok := PlannedObjects(bad); ok {
			t.Errorf("PlannedObjects accepted %q", bad)
		}
	}
	if got, ok := PlannedObjects(""); !ok || got != "" {
		t.Errorf("an empty plan gives %q, %v", got, ok)
	}
}

func TestPlanDifferences(t *testing.T) {
	plan := `{"@type":"update","object":"X","value":{"a":1,"b":{"c":"x"},"l":{"0":{"k":"p"},"1":{"k":"q"}}}}` + "\n" +
		`{"@type":"reconcile","object":"Y","matchOn":["name"],"value":{"n1":{"name":"one","v":5},"n2":{"name":"two","v":6}}}` + "\n" +
		`{"@type":"create","object":"Z","value":{"z":{"q":1}}}` + "\n"
	cases := []struct {
		name     string
		snapshot string
		want     []string
	}{
		{"every value stored, with another spelling of a number and the list reordered",
			`{"@type":"update","object":"X","value":{"a":1.0,"b":{"c":"x"},"l":{"7":{"k":"q"},"8":{"k":"p"}}}}` + "\n" +
				`{"@type":"reconcile","object":"Y","value":{"i1":{"name":"one","v":5},"i2":{"name":"two","v":6}}}`, nil},
		{"an extra stored member the plan does not set",
			`{"@type":"update","object":"X","value":{"a":1,"b":{"c":"x","d":1},"l":{"0":{"k":"p"},"1":{"k":"q"}}}}` + "\n" +
				`{"@type":"reconcile","object":"Y","value":{"i1":{"name":"one","v":5},"i2":{"name":"two","v":6}}}`, nil},
		{"values that differ",
			`{"@type":"update","object":"X","value":{"a":2,"b":{"c":"y"},"l":{"0":{"k":"p"},"1":{"k":"q"}}}}` + "\n" +
				`{"@type":"reconcile","object":"Y","value":{"i1":{"name":"one","v":9},"i2":{"name":"two","v":6}}}`,
			[]string{"X.a: plan 1, stored 2", "X.b.c: plan \"x\", stored \"y\"", "Y n1.v: plan 5, stored 9"}},
		{"a planned item that is not stored and a stored item that the reconcile lacks",
			`{"@type":"update","object":"X","value":{"a":1,"b":{"c":"x"},"l":{"0":{"k":"p"},"1":{"k":"q"}}}}` + "\n" +
				`{"@type":"reconcile","object":"Y","value":{"i1":{"name":"one","v":5},"i3":{"name":"other","v":1}}}`,
			[]string{"Y n2: not stored", "Y other: stored, and the plan's reconcile lacks it"}},
		{"nothing stored", `{"@type":"update","object":"X","value":{}}`, []string{"X.a: not stored", "X.b: not stored", "X.l: not stored", "Y n1: not stored", "Y n2: not stored"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, ok := PlanDifferences(plan, c.snapshot)
			if !ok {
				t.Fatal("PlanDifferences failed")
			}
			var lines []string
			if got != "" {
				lines = strings.Split(strings.TrimSuffix(got, "\n"), "\n")
			}
			if len(lines) != len(c.want) {
				t.Fatalf("got %q, want %q", lines, c.want)
			}
			for i := range lines {
				if lines[i] != c.want[i] {
					t.Errorf("line %d is %q, want %q", i, lines[i], c.want[i])
				}
			}
		})
	}
	for _, bad := range []string{`{"@type":"update"}`, `{`, `[]`} {
		if _, ok := PlanDifferences(plan, bad); ok {
			t.Errorf("PlanDifferences accepted the snapshot %q", bad)
		}
		if _, ok := PlanDifferences(bad, "{}"); ok {
			t.Errorf("PlanDifferences accepted the plan %q", bad)
		}
	}
}

func TestPlanDifferencesOfTheRealPlanAgainstItself(t *testing.T) {
	plan, _ := StalwartPlan(false, "example.org", "a.org", "me@example.org", "sel", "user", "vm.example.org", "email-smtp.us-east-2.amazonaws.com", "AKIAIOSFODNN7EXAMPLE", "$2a$12$hash")
	if got, ok := PlanDifferences(plan, plan); !ok || got != "" {
		t.Errorf("the plan differs from itself: %q, %v", got, ok)
	}
	// A weakened stored value shows up as a difference.
	weaker := strings.Replace(plan, `"authBanPeriod":3600000`, `"authBanPeriod":0`, 1)
	if got, ok := PlanDifferences(plan, weaker); !ok || !strings.Contains(got, "Security.authBanPeriod: plan 3600000, stored 0") {
		t.Errorf("got %q, %v", got, ok)
	}
	// A stored listener that the plan lacks is a difference, because the plan reconciles NetworkListener.
	extra := strings.Replace(plan, `"https":{"name":"https"`, `"extra":{"name":"extra","protocol":"smtp"},"https":{"name":"https"`, 1)
	if got, ok := PlanDifferences(plan, extra); !ok || !strings.Contains(got, "NetworkListener extra: stored, and the plan's reconcile lacks it") {
		t.Errorf("got %q, %v", got, ok)
	}
}

func TestPlanDifferencesMatchOnTreatsAMissingMemberAsNull(t *testing.T) {
	reconcile := func(item string) string {
		return `{"@type":"reconcile","object":"Y","matchOn":["k"],"value":{"a":` + item + `}}`
	}
	cases := []struct {
		name, plan, snapshot, want string
	}{
		{"planned member missing, stored null", reconcile(`{"v":1}`), reconcile(`{"k":null,"v":1}`), ""},
		{"planned null, stored member missing", reconcile(`{"k":null,"v":1}`), reconcile(`{"v":1}`), "Y a.k: not stored\n"},
		{"both missing", reconcile(`{"v":1}`), reconcile(`{"v":1}`), ""},
		{"planned member missing, stored a string", reconcile(`{"v":1}`), reconcile(`{"k":"x","v":1}`),
			"Y a: not stored\nY x: stored, and the plan's reconcile lacks it\n"},
		{"planned a string, stored member missing", reconcile(`{"k":"x","v":1}`), reconcile(`{"v":1}`),
			"Y a: not stored\nY : stored, and the plan's reconcile lacks it\n"},
	}
	for _, c := range cases {
		got, ok := PlanDifferences(c.plan, c.snapshot)
		if !ok || got != c.want {
			t.Errorf("%s: got %q, %v, want %q", c.name, got, ok, c.want)
		}
	}
}

func TestModuleBlocklist(t *testing.T) {
	m := installFakeMachine(t)
	m.files["/k/modules.dep"] = "kernel/net/a-b.ko.xz: kernel/lib/lib.ko.xz\nkernel/lib/lib.ko.xz:\nkernel/net/other.ko.xz: kernel/lib/lib.ko.xz\nkernel/fs/zzz.ko.xz:\nkernel/fs/vfat.ko.xz: kernel/fs/fat.ko.xz\nkernel/fs/fat.ko.xz:\n"
	m.files["/k/modules.builtin"] = "kernel/fs/ext4.ko\n"
	m.files["/load/one.conf"] = "# a comment\n\na-b\nvfat extra\next4\n"
	m.files["/load/ignored.txt"] = "zzz\n"
	got, ok := ModuleBlocklist("/k", "/load")
	if want := "install other /bin/false\ninstall zzz /bin/false\n"; !ok || got != want {
		t.Errorf("ModuleBlocklist = %q, %v, want %q", got, ok, want)
	}
	m.files["/load/two.conf"] = "a_b\n"
	if again, _ := ModuleBlocklist("/k", "/load"); again != got {
		t.Errorf("a hyphen and an underscore named two modules: %q", again)
	}
	m.files["/load/two.conf"] = "missing\n"
	if _, ok := ModuleBlocklist("/k", "/load"); ok {
		t.Error("a module that the kernel lacks was accepted")
	}
	delete(m.files, "/k/modules.builtin")
	if _, ok := ModuleBlocklist("/k", "/load"); ok {
		t.Error("a kernel without modules.builtin was accepted")
	}
}
