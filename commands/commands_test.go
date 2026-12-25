package commands

import (
	"maps"
	"math/big"
	"math/rand"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// largestInteger is the largest value of 18 digits.
const largestInteger = 999999999999999999

func TestParseIntegerAgreesWithExactArithmetic(t *testing.T) {
	random := rand.New(rand.NewSource(4))
	limit := new(big.Rat).SetInt64(largestInteger)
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
	for literal, want := range map[string]int{"5": 5, "5.0": 5, "5e0": 5, "50e-1": 5, "-0": 0, "0e5": 0, "999999999999999999": largestInteger, "0.5e1": 5} {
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
	for key, want := range map[string]bool{"a": true, "A9": true, "mail-password-hash": true, "key-laptop.1_x": true, "": false, ".hidden": false, "-a": false,
		"_a": false, "a/b": false, "../a": false, "a b": false, "a\n": false, "ü": false, "a\x00": false} {
		if IsSecretStoreKey(key) != want {
			t.Errorf("IsSecretStoreKey(%q) = %v, want %v", key, !want, want)
		}
	}
}

func TestFillSettings(t *testing.T) {
	const settings = `{"COUNT":2,"NAME":"a\"b"}`
	filled, ok := FillSettings(`["${COUNT}","x=${NAME}","$HOME"]`, settings)
	if want := `["2","x=a\"b","$HOME"]`; !ok || filled != want {
		t.Errorf("FillSettings = %q, %v, want %q", filled, ok, want)
	}
	if _, ok := FillSettings(`["${ABSENT}"]`, settings); ok {
		t.Error("FillSettings took a name that the settings lack")
	}
}

func TestSettings(t *testing.T) {
	cases := []struct {
		name string
		text string
		want map[string]string
		ok   bool
	}{
		{"strings", `{"A":"x","B_1":"it's\ny"}`, map[string]string{"A": "x", "B_1": "it's\ny"}, true},
		{"numbers", `{"A":5,"B":5.0,"C":50e-1,"D":0,"E":999999999999999999}`, map[string]string{"A": "5", "B": "5", "C": "5", "D": "0", "E": "999999999999999999"}, true},
		{"list", `{"A":["x","y z"],"B":[]}`, map[string]string{"A": "x, y z", "B": ""}, true},
		{"empty", `{}`, map[string]string{}, true},
		{"repeated name", `{"A":"1","A":"2"}`, map[string]string{"A": "2"}, true},
		{"lowercase name", `{"a":"x"}`, nil, false},
		{"name with a dash", `{"A-B":"x"}`, nil, false},
		{"name with a leading digit", `{"1A":"x"}`, nil, false},
		{"empty name", `{"":"x"}`, nil, false},
		{"negative number", `{"A":-1}`, nil, false},
		{"fraction", `{"A":0.5}`, nil, false},
		{"too large", `{"A":1000000000000000000}`, nil, false},
		{"exponent too large", `{"A":1e400}`, nil, false},
		{"nested object", `{"A":{"B":"x"}}`, nil, false},
		{"list of numbers", `{"A":[1]}`, nil, false},
		{"true", `{"A":true}`, nil, false},
		{"null", `{"A":null}`, nil, false},
		{"not an object", `["x"]`, nil, false},
		{"invalid JSON", `{"A":"x"`, nil, false},
		{"trailing text", `{"A":"x"} x`, nil, false},
		{"invalid UTF-8", "{\"A\":\"\xff\"}", nil, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, ok := Settings(c.text)
			if ok != c.ok || !maps.Equal(got, c.want) {
				t.Errorf("Settings(%q) = %q, %v, want %q, %v", c.text, got, ok, c.want, c.ok)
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

func TestFetchParameterOneKey(t *testing.T) {
	m := installFakeMachine(t)
	m.awsAnswers[`ssm AmazonSSM.GetParameter {"Name":"/sealed-go-linux-vm/domain","WithDecryption":true}`] = `{"Parameter":{"Name":"/sealed-go-linux-vm/domain","Value":"example.org\nline"}}`
	if value, ok := readParameterValue("domain"); !ok || value != "example.org\nline" {
		t.Errorf("value %q, logs %v, requests %v", value, m.logs, m.awsRequests)
	}
	for _, answer := range []string{`[`, `{}`, `{"Parameter":{}}`, `{"Parameter":{"Value":1}}`} {
		m := installFakeMachine(t)
		m.awsAnswers[`ssm AmazonSSM.GetParameter {"Name":"/sealed-go-linux-vm/k","WithDecryption":true}`] = answer
		if _, ok := readParameterValue("k"); ok {
			t.Errorf("readParameterValue accepted the answer %q", answer)
		}
	}
	installFakeMachine(t)
	if _, ok := readParameterValue("k"); ok {
		t.Error("readParameterValue succeeded when the call failed")
	}
}

func TestListParameterKeysReadsEveryPage(t *testing.T) {
	m := installFakeMachine(t)
	m.awsAnswers[`ssm AmazonSSM.GetParametersByPath {"Path":"/sealed-go-linux-vm/"}`] = `{"Parameters":[{"Name":"/sealed-go-linux-vm/b"},{"Name":"/sealed-go-linux-vm/a"}],"NextToken":"t\"1"}`
	m.awsAnswers[`ssm AmazonSSM.GetParametersByPath {"Path":"/sealed-go-linux-vm/","NextToken":"t\"1"}`] = `{"Parameters":[{"Name":"/sealed-go-linux-vm/c"}],"NextToken":null}`
	if keys, ok := listParameterKeys(); !ok || !slices.Equal(keys, []string{"b", "a", "c"}) || len(m.awsRequests) != 2 {
		t.Errorf("keys %q, requests %v, logs %v", keys, m.awsRequests, m.logs)
	}
	bad := []string{`[`, `{}`, `{"Parameters":{}}`, `{"Parameters":[{}]}`, `{"Parameters":[],"NextToken":1}`}
	for _, page := range bad {
		m := installFakeMachine(t)
		m.awsAnswers[`ssm AmazonSSM.GetParametersByPath {"Path":"/sealed-go-linux-vm/"}`] = page
		if _, ok := listParameterKeys(); ok {
			t.Errorf("listParameterKeys accepted the page %q", page)
		}
	}
	m = installFakeMachine(t)
	m.awsAnswers[`ssm AmazonSSM.GetParametersByPath {"Path":"/sealed-go-linux-vm/"}`] = `{"Parameters":[]}`
	if keys, ok := listParameterKeys(); !ok || len(keys) != 0 {
		t.Errorf("an empty page gives %q", keys)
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

func TestOnlyTheReleaseTestVMTakesStagingCertificates(t *testing.T) {
	for role, expected := range map[string]string{
		"sealed-go-linux-vm":              "",
		"sealed-go-linux-release-test-vm": "TS_DEBUG_ACME_DIRECTORY_URL=https://acme-staging-v02.api.letsencrypt.org/directory\n",
	} {
		m := installFakeMachine(t)
		fetchInstanceRole = func() (string, bool) { return role, true }
		path := "/sealed-go-linux-vm/"
		if role == "sealed-go-linux-release-test-vm" {
			path = "/sealed-go-linux-release-test/"
		}
		m.awsAnswers[`ssm AmazonSSM.GetParametersByPath {"Path":"`+path+`"}`] = `{"Parameters":[]}`
		for key, value := range map[string]string{
			"domain": "test.example", "acme-email": "a@test.example", "website-alias-domains": "www.test.example", "mail-alias-domains": ",",
			"mail-user": "test", "dkim-selector": "test", "relay-host": "relay.test.example", "relay-username": "RELEASETESTRELAYUSER",
			"mta-sts-mode": "testing", "mta-sts-max-age": "86400",
		} {
			m.awsAnswers[`ssm AmazonSSM.GetParameter {"Name":"`+path+key+`","WithDecryption":true}`] = `{"Parameter":{"Value":"` + value + `"}}`
		}
		// The boot stops later, at the secrets that the fake's secret store lacks.
		BootConfiguration("/state", "/run/boot-configuration")
		if written, ok := m.files["/run/tailscaled-environment/environment"]; !ok || written != expected {
			t.Errorf("role %s wrote %q, %v, want %q; logs %q", role, written, ok, expected, m.logs)
		}
	}
}

func TestParameterPathFollowsTheRole(t *testing.T) {
	m := installFakeMachine(t)
	fetchInstanceRole = func() (string, bool) { return "sealed-go-linux-release-test-vm", true }
	m.awsAnswers[`ssm AmazonSSM.GetParameter {"Name":"/sealed-go-linux-release-test/domain","WithDecryption":true}`] = `{"Parameter":{"Value":"test.example"}}`
	if value, ok := readParameterValue("domain"); !ok || value != "test.example" {
		t.Errorf("readParameterValue = %q, %v", value, ok)
	}
}
