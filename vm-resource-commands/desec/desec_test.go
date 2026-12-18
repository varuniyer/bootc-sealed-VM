package desec

import (
	"net/http"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"vm-resources/internal/desecfake"
)

func TestRunTokenEndsAtItsMaxAge(t *testing.T) {
	fake := desecfake.New(t, "example.org")
	runToken, failure := CreateRunToken(fake.URL, desecfake.TokenManagementToken, "provision")
	if failure != "" {
		t.Fatal(failure)
	}
	// A build instance powers off after three hours (infrastructure.yaml), and provision writes DNS
	// through the token after its build.
	created := fake.Tokens[0]
	if !created.MaxAgeSet || created.MaxAgeSeconds <= 3*3600 || created.MaxAgeSeconds > 24*3600 {
		t.Fatalf("the run token's max_age is set %v to %v seconds, want between three hours and a day", created.MaxAgeSet, created.MaxAgeSeconds)
	}
	created.Created = time.Now().Add(-time.Duration(created.MaxAgeSeconds-60) * time.Second)
	if _, failure := runToken.FetchZones(); failure != "" {
		t.Errorf("a minute before its max_age the token got %q", failure)
	}
	created.Created = time.Now().Add(-time.Duration(created.MaxAgeSeconds+60) * time.Second)
	if _, failure := runToken.FetchZones(); !strings.Contains(failure, "401") {
		t.Errorf("a minute after its max_age the token got %q, want 401", failure)
	}
	if failure := runToken.Delete(); failure != "" || len(fake.Tokens) != 0 {
		t.Errorf("Delete of the ended token: %q, tokens left %v", failure, fake.Tokens)
	}
}

func TestFakeRefusesWhatDeSECRefuses(t *testing.T) {
	fake := desecfake.New(t, "example.org")
	runToken, failure := CreateRunToken(fake.URL, desecfake.TokenManagementToken, "provision")
	if failure != "" {
		t.Fatal(failure)
	}
	policy := rrsetPolicy{Domain: "example.org", Subname: "mail", Type: "A", HasDomain: true, HasSubname: true, HasType: true, PermWrite: true}
	if failure := runToken.addPolicy(policy); failure != "" {
		t.Fatal(failure)
	}
	if failure := runToken.addPolicy(policy); !strings.Contains(failure, "409") {
		t.Errorf("a second policy for one RRset got %q, want 409", failure)
	}
	if _, failure := call(http.MethodPatch, runToken.api+"/domains/example.org/rrsets/", runToken.token,
		`[{"records":["192.0.2.1"],"subname":"mail","ttl":3600,"type":"A"},{"records":["192.0.2.2"],"subname":"mail","ttl":3600,"type":"A"}]`, false, 0); !strings.Contains(failure, "400") {
		t.Errorf("a PATCH naming one RRset twice got %q, want 400", failure)
	}
	if _, failure := call(http.MethodPost, fake.URL+"/auth/tokens/", desecfake.TokenManagementToken, `{"allowed_subnets":null,"name":"null subnets"}`, false, 0); !strings.Contains(failure, "400") {
		t.Errorf("a token with null allowed_subnets got %q, want 400", failure)
	}
	for _, maxAge := range []string{"4 hours", "1:04:00:00", "365001 00:00:00"} {
		_, failure := call(http.MethodPost, fake.URL+"/auth/tokens/", desecfake.TokenManagementToken, `{"max_age":`+strconv.Quote(maxAge)+`,"name":"max age"}`, false, 0)
		if !strings.Contains(failure, "400") {
			t.Errorf("a token with max_age %q got %q, want 400", maxAge, failure)
		}
	}
	if _, failure := call(http.MethodPost, fake.URL+"/auth/tokens/", desecfake.TokenManagementToken, `{"max_age":"04:00","name":"omitted subnets"}`, false, 0); failure != "" {
		t.Fatal(failure)
	}
	tokens := fake.TokensNamed("omitted subnets")
	if len(tokens) != 1 || !slices.Equal(tokens[0].AllowedSubnets, []string{"0.0.0.0/0", "::/0"}) {
		t.Errorf("omitting allowed_subnets returned %+v, want one token that admits every address", tokens)
	}
}
