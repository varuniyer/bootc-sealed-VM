package resources

import (
	"bytes"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/sesv2"
	sesv2types "github.com/aws/aws-sdk-go-v2/service/sesv2/types"

	"vm-resources/machine"
)

func easyDKIMIdentity(mailFromDomain string) *sesv2.GetEmailIdentityOutput {
	identity := &sesv2.GetEmailIdentityOutput{DkimAttributes: &sesv2types.DkimAttributes{Tokens: []string{"aaa111", "bbb222", "ccc333"}, SigningHostedZone: aws.String("dkim.amazonses.com")}}
	if mailFromDomain != "" {
		identity.MailFromAttributes = &sesv2types.MailFromAttributes{MailFromDomain: aws.String(mailFromDomain)}
	}
	return identity
}

// redirectDesec sends the requests that the commands make to deSEC's API to the fake account's server.
func redirectDesec(t *testing.T, account *fakeAccount) {
	t.Helper()
	local, err := url.Parse(account.desec.URL)
	if err != nil {
		t.Fatal(err)
	}
	defaultClient := http.DefaultClient
	http.DefaultClient = &http.Client{Transport: roundTripFunc(func(request *http.Request) (*http.Response, error) {
		path, isAPI := strings.CutPrefix(request.URL.Path, "/api/v1")
		if request.URL.Host != "desec.io" || !isAPI {
			t.Fatalf("the command sent an unexpected HTTP request to %s", request.URL)
		}
		request = request.Clone(request.Context())
		request.URL.Scheme, request.URL.Host, request.URL.Path = local.Scheme, local.Host, path
		return http.DefaultTransport.RoundTrip(request)
	})}
	t.Cleanup(func() { http.DefaultClient = defaultClient })
}

func TestRunCreatesTheSESIdentityAndItsRecordsOnce(t *testing.T) {
	account := newFakeAccount(t)
	useRunAccount(t, account)
	redirectDesec(t, account)
	var log bytes.Buffer
	machine.UseLog(&log)
	account.desec.Records["bounce.example.org TXT"] = []string{`"other-verification"`, `"v=spf1 -all"`}
	wantLog := "create-ses-identity created the SES identity example.org in us-east-2.\n" +
		"create-ses-identity set the MAIL FROM domain of example.org to bounce.example.org.\n" +
		"create-ses-identity wrote the SES records of example.org.\n"
	if status := Run([]string{"create-ses-identity"}); status != 0 || log.String() != wantLog || !slices.Equal(account.writes(0), []string{"SESv2.CreateEmailIdentity", "SESv2.PutEmailIdentityMailFromAttributes"}) {
		t.Fatalf("create-ses-identity returned %d, log %q, writes %v", status, log.String(), account.writes(0))
	}
	want := map[string][]string{
		"aaa111._domainkey.example.org CNAME": {"aaa111.dkim.amazonses.com."},
		"bbb222._domainkey.example.org CNAME": {"bbb222.dkim.amazonses.com."},
		"ccc333._domainkey.example.org CNAME": {"ccc333.dkim.amazonses.com."},
		"bounce.example.org MX":               {"10 feedback-smtp.us-east-2.amazonses.com."},
		// The SPF value replaces the old one and the other verification value stays.
		"bounce.example.org TXT": {`"other-verification"`, `"v=spf1 include:amazonses.com ~all"`},
	}
	for key, records := range want {
		if !slices.Equal(account.desec.Records[key], records) {
			t.Errorf("%s holds %v, not %v", key, account.desec.Records[key], records)
		}
	}
	if account.desec.Reads != 2 || account.desec.Patches != 1 || len(account.desec.TokensNamed("create-ses-identity")) != 0 || !slices.Equal(account.prompts, []string{"deSEC token-management token"}) {
		t.Errorf("the run made %d DNS reads and %d patches, left tokens %v, and asked %v", account.desec.Reads, account.desec.Patches, account.desec.TokensNamed("create-ses-identity"), account.prompts)
	}
	log.Reset()
	calls := len(account.aws.Calls)
	if status := Run([]string{"create-ses-identity"}); status != 0 || log.String() != "The SES records of example.org are unchanged.\n" || account.desec.Patches != 1 || len(account.writes(calls)) != 0 || len(account.desec.TokensNamed("create-ses-identity")) != 0 {
		t.Errorf("the rerun returned %d, log %q, patches %d, writes %v", status, log.String(), account.desec.Patches, account.writes(calls))
	}
}

func TestRunKeepsTheMailFromDomainOfAnIdentityThatHoldsIt(t *testing.T) {
	account := newFakeAccount(t)
	account.emailIdentity = easyDKIMIdentity("bounce.example.org")
	useRunAccount(t, account)
	redirectDesec(t, account)
	if status := Run([]string{"create-ses-identity"}); status != 0 || len(account.writes(0)) != 0 || account.desec.Patches != 1 {
		t.Errorf("create-ses-identity returned %d, wrote %v, patched %d times", status, account.writes(0), account.desec.Patches)
	}
}

func TestRunSetsTheMailFromDomainOfAnExistingIdentity(t *testing.T) {
	account := newFakeAccount(t)
	account.emailIdentity = easyDKIMIdentity("other.example.org")
	useRunAccount(t, account)
	redirectDesec(t, account)
	if status := Run([]string{"create-ses-identity"}); status != 0 || !slices.Equal(account.writes(0), []string{"SESv2.PutEmailIdentityMailFromAttributes"}) || aws.ToString(account.emailIdentity.MailFromAttributes.MailFromDomain) != "bounce.example.org" {
		t.Errorf("create-ses-identity returned %d, wrote %v, MAIL FROM %v", status, account.writes(0), account.emailIdentity.MailFromAttributes)
	}
}

func TestRunWritesNothingForAnIdentityWithoutEasyDKIM(t *testing.T) {
	account := newFakeAccount(t)
	account.emailIdentity = &sesv2.GetEmailIdentityOutput{DkimAttributes: &sesv2types.DkimAttributes{}}
	useRunAccount(t, account)
	redirectDesec(t, account)
	before := maps.Clone(account.desec.Records)
	var log bytes.Buffer
	machine.UseLog(&log)
	if status := Run([]string{"create-ses-identity"}); status != 1 || !strings.Contains(log.String(), "holds no Easy DKIM tokens") || len(account.writes(0)) != 0 || len(account.prompts) != 0 || !maps.EqualFunc(before, account.desec.Records, slices.Equal) {
		t.Errorf("create-ses-identity returned %d, log %q, wrote %v, asked %v", status, log.String(), account.writes(0), account.prompts)
	}
}

func TestRunTakesNoArgumentForTheSESIdentity(t *testing.T) {
	account := newFakeAccount(t)
	useRunAccount(t, account)
	var log bytes.Buffer
	machine.UseLog(&log)
	if status := Run([]string{"create-ses-identity", "example.org"}); status != 1 || !strings.Contains(log.String(), noArgumentsFailure) || len(account.writes(0)) != 0 {
		t.Errorf("an argument returned %d with log %q", status, log.String())
	}
}

func TestRunRequestsProductionAccessOnceForAVerifiedIdentity(t *testing.T) {
	account := newFakeAccount(t)
	account.emailIdentity = easyDKIMIdentity("bounce.example.org")
	account.emailIdentity.VerifiedForSendingStatus = true
	useRunAccount(t, account)
	var log bytes.Buffer
	machine.UseLog(&log)
	if status := Run([]string{"request-ses-production-access"}); status != 0 || log.String() != "request-ses-production-access asked AWS to lift the sandbox's limits for SES in us-east-2. AWS answers within 96 hours.\n" || !slices.Equal(account.writes(0), []string{"SESv2.PutAccountDetails"}) {
		t.Fatalf("request-ses-production-access returned %d, log %q, writes %v", status, log.String(), account.writes(0))
	}
	log.Reset()
	calls := len(account.aws.Calls)
	if status := Run([]string{"request-ses-production-access"}); status != 0 || log.String() != "AWS is reviewing the request for SES in us-east-2.\n" || len(account.writes(calls)) != 0 {
		t.Errorf("the rerun returned %d, log %q, writes %v", status, log.String(), account.writes(calls))
	}
}

func TestRunAsksForNoProductionAccessThatItCannotUse(t *testing.T) {
	granted := sesv2.GetAccountOutput{ProductionAccessEnabled: true}
	denied := sesv2.GetAccountOutput{Details: &sesv2types.AccountDetails{ReviewDetails: &sesv2types.ReviewDetails{Status: sesv2types.ReviewStatusDenied}}}
	unverified := easyDKIMIdentity("bounce.example.org")
	for name, test := range map[string]struct {
		sesAccount sesv2.GetAccountOutput
		identity   *sesv2.GetEmailIdentityOutput
		status     int
		log        string
	}{
		"production access already granted": {granted, nil, 0, "already lifts the sandbox's limits"},
		"a denied request":                  {denied, unverified, 1, "as DENIED"},
		"no identity":                       {sesv2.GetAccountOutput{}, nil, 1, "has not verified an identity for example.org"},
		"an identity SES has not verified":  {sesv2.GetAccountOutput{}, unverified, 1, "has not verified an identity for example.org"},
	} {
		t.Run(name, func(t *testing.T) {
			account := newFakeAccount(t)
			account.sesAccount, account.emailIdentity = test.sesAccount, test.identity
			useRunAccount(t, account)
			var log bytes.Buffer
			machine.UseLog(&log)
			if status := Run([]string{"request-ses-production-access"}); status != test.status || !strings.Contains(log.String(), test.log) || len(account.writes(0)) != 0 {
				t.Errorf("request-ses-production-access returned %d, log %q, writes %v", status, log.String(), account.writes(0))
			}
		})
	}
}
