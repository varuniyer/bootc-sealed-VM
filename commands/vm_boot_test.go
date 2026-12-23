package commands

import (
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

// fakeBoot records what a step or service of the boot does beyond what fakeMachine records.
type fakeBoot struct {
	*fakeMachine
	clock time.Time
}

func installFakeBoot(t *testing.T) *fakeBoot {
	t.Helper()
	m := &fakeBoot{fakeMachine: installFakeMachine(t)}
	savedNow, savedSend := now, httpSend
	t.Cleanup(func() {
		now, httpSend = savedNow, savedSend
	})
	now = func() time.Time { return m.clock }
	return m
}

// The expected header is curl 8.21.0's, from --aws-sigv4 'aws:amz:us-east-2:ssm' for the same request.
func TestAuthorizationAgreesWithCurl(t *testing.T) {
	got := authorization("ASIAFAKE", "s3cr+/et", "us-east-2", "ssm", [][2]string{
		{"content-type", "application/x-amz-json-1.1"}, {"host", "ssm.us-east-2.amazonaws.com"}, {"x-amz-date", "20261223T122859Z"},
		{"x-amz-security-token", "tok=="}, {"x-amz-target", "AmazonSSM.GetParameter"}},
		`{"Name":"/bootc-vm/domain","WithDecryption":true}`)
	want := "AWS4-HMAC-SHA256 Credential=ASIAFAKE/20261223/us-east-2/ssm/aws4_request, SignedHeaders=content-type;host;x-amz-date;x-amz-security-token;x-amz-target, Signature=eadb283325c843bc9b6f4ea651fdfd2c5550843eb3bcad3ae28dba9a24f07d98"
	if got != want {
		t.Errorf("authorization = %q, want %q", got, want)
	}
}

func TestAwsAPI(t *testing.T) {
	// installFakeMachine, which installFakeBoot calls, replaces awsAPI, which this test calls.
	signedAPI := awsAPI
	m := installFakeBoot(t)
	awsAPI = signedAPI
	var requests []string
	status := 200
	httpSend = func(request *http.Request) (int, string, error) {
		body := ""
		if request.Body != nil {
			data, _ := io.ReadAll(request.Body)
			body = string(data)
		}
		requests = append(requests, request.Method+" "+request.URL.String())
		switch request.URL.Path {
		case "/latest/api/token":
			return 200, "imds-token", nil
		case "/latest/meta-data/placement/region":
			return 200, "us-east-2", nil
		case "/latest/meta-data/iam/security-credentials/":
			return 200, "bootc-vm\n", nil
		case "/latest/meta-data/iam/security-credentials/bootc-vm":
			return 200, `{"AccessKeyId":"A","SecretAccessKey":"S","Token":"T"}`, nil
		}
		if body != "{}" || request.Header.Get("x-amz-target") != "Target" || !strings.Contains(request.Header.Get("Authorization"), "/us-east-2/ecr/aws4_request,") {
			t.Errorf("request %v %q", request.Header, body)
		}
		return status, "answer", nil
	}
	if answer, ok := awsAPI("api.ecr", "Target", "{}"); !ok || answer != "answer" || requests[len(requests)-1] != "POST https://api.ecr.us-east-2.amazonaws.com/" {
		t.Errorf("answer %q, requests %v, logs %v", answer, requests, m.logs)
	}
	status = 400
	if _, ok := awsAPI("api.ecr", "Target", "{}"); ok || m.logs[len(m.logs)-1] != "Target answered HTTP status 400." {
		t.Errorf("a refused call: logs %q", m.logs)
	}
}
