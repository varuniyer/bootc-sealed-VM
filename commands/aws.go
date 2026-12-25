package commands

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"strconv"
	"strings"
)

// imdsURL names the instance metadata service, an address that confined.json's packet filter restricts.
const imdsURL = "http://169.254.169.254/latest"

// send sends request and returns the body of a successful answer. It logs any other outcome, and
// purpose names the request in that line, because a header can hold a secret.
func send(purpose string, request *http.Request) (string, bool) {
	status, body, err := httpSend(request)
	if err != nil {
		logLine(purpose + " failed: " + err.Error())
		return "", false
	}
	if status < 200 || status >= 300 {
		logLine(purpose + " answered HTTP status " + strconv.Itoa(status) + ".")
		return "", false
	}
	return body, true
}

// InstanceMetadata returns a function that reads a path under IMDS's meta-data with one session token.
func InstanceMetadata() (func(path string) (string, bool), bool) {
	tokenRequest, err := http.NewRequest("PUT", imdsURL+"/api/token", nil)
	if err != nil {
		return nil, false
	}
	tokenRequest.Header.Set("X-aws-ec2-metadata-token-ttl-seconds", "60")
	token, ok := send("The request for an IMDS token", tokenRequest)
	return func(path string) (string, bool) {
		metadataRequest, err := http.NewRequest("GET", imdsURL+"/meta-data/"+path, nil)
		if err != nil {
			return "", false
		}
		metadataRequest.Header.Set("X-aws-ec2-metadata-token", token)
		return send("The IMDS request for "+path, metadataRequest)
	}, ok
}

var fetchInstanceRole = func() (string, bool) {
	fetchMetadata, ok := InstanceMetadata()
	if !ok {
		return "", false
	}
	role, ok := fetchMetadata("iam/security-credentials/")
	return strings.TrimRight(role, "\n"), ok
}

// awsAPI calls the action target of the AWS service whose endpoint prefix is service with the JSON
// request, as the VM's instance role, and returns the response.
var awsAPI = func(service string, target string, request string) (string, bool) {
	fetchMetadata, ok := InstanceMetadata()
	if !ok {
		return "", false
	}
	region, ok := fetchMetadata("placement/region")
	if !ok {
		return "", false
	}
	role, ok := fetchInstanceRole()
	if !ok {
		return "", false
	}
	answer, ok := fetchMetadata("iam/security-credentials/" + role)
	if !ok {
		return "", false
	}
	accessKeyID, secretAccessKey, sessionToken, ok := roleCredentials(answer)
	if !ok {
		logLine("IMDS's answer holds no usable credentials of the role.")
		return "", false
	}
	httpRequest, err := http.NewRequest("POST", "https://"+service+"."+region+".amazonaws.com/", strings.NewReader(request))
	if err != nil {
		logLine("The request for " + target + " failed: " + err.Error())
		return "", false
	}
	headers := [][2]string{
		{"content-type", "application/x-amz-json-1.1"},
		{"host", httpRequest.URL.Host},
		{"x-amz-date", now().UTC().Format("20060102T150405Z")},
		{"x-amz-security-token", sessionToken},
		{"x-amz-target", target},
	}
	for _, header := range headers {
		if header[0] != "host" {
			httpRequest.Header.Set(header[0], header[1])
		}
	}
	httpRequest.Header.Set("Authorization", authorization(accessKeyID, secretAccessKey, region, service, headers, request))
	return send(target, httpRequest)
}

// authorization returns the Signature Version 4 Authorization header of a POST of body to "/" with
// headers, which have lowercase names in sorted order and include x-amz-date.
// https://docs.aws.amazon.com/IAM/latest/UserGuide/reference_sigv-create-signed-request.html
func authorization(accessKeyID string, secretAccessKey string, region string, service string, headers [][2]string, body string) string {
	var names []string
	canonical := "POST\n/\n\n"
	date := ""
	for _, header := range headers {
		names = append(names, header[0])
		canonical += header[0] + ":" + strings.TrimSpace(header[1]) + "\n"
		if header[0] == "x-amz-date" {
			date = header[1]
		}
	}
	signedHeaders := strings.Join(names, ";")
	canonical += "\n" + signedHeaders + "\n" + sha256Hex(body)
	day, _, _ := strings.Cut(date, "T")
	scope := day + "/" + region + "/" + service + "/aws4_request"
	key := []byte("AWS4" + secretAccessKey)
	for _, part := range []string{day, region, service, "aws4_request", "AWS4-HMAC-SHA256\n" + date + "\n" + scope + "\n" + sha256Hex(canonical)} {
		mac := hmac.New(sha256.New, key)
		mac.Write([]byte(part))
		key = mac.Sum(nil)
	}
	return "AWS4-HMAC-SHA256 Credential=" + accessKeyID + "/" + scope + ", SignedHeaders=" + signedHeaders + ", Signature=" + hex.EncodeToString(key)
}

func sha256Hex(text string) string {
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:])
}
