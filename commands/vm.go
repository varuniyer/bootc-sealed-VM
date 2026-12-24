package commands

import (
	"regexp"
	"strings"
)

// vmParameterPath is the path of the VM's Parameter Store keys, which the vm-resources commands write.
const vmParameterPath = "/bootc-vm/"

// roleCredentials returns the role's credentials in answer, IMDS's JSON object with AccessKeyId,
// SecretAccessKey, and Token, and fails unless each is a printable string.
func roleCredentials(answer string) (accessKeyID string, secretAccessKey string, sessionToken string, ok bool) {
	start, ok := DocumentStart(answer)
	if !ok {
		return "", "", "", false
	}
	accessKeyID, ok = memberText(answer, start, "AccessKeyId")
	if !ok || !isPrintable(accessKeyID) {
		return "", "", "", false
	}
	secretAccessKey, ok = memberText(answer, start, "SecretAccessKey")
	if !ok || !isPrintable(secretAccessKey) {
		return "", "", "", false
	}
	sessionToken, ok = memberText(answer, start, "Token")
	if !ok || !isPrintable(sessionToken) {
		return "", "", "", false
	}
	return accessKeyID, secretAccessKey, sessionToken, true
}

func readParameterValue(key string) (string, bool) {
	answer, ok := awsAPI("ssm", "AmazonSSM.GetParameter", "{\"Name\":"+quote(vmParameterPath+key)+",\"WithDecryption\":true}")
	if !ok {
		return "", false
	}
	start, ok := DocumentStart(answer)
	if !ok {
		logLine("Parameter Store's answer is no JSON object.")
		return "", false
	}
	parameter, ok := memberValue(answer, start, "Parameter")
	if !ok {
		logLine("Parameter Store's answer holds no parameter.")
		return "", false
	}
	value, ok := memberText(answer, parameter, "Value")
	if !ok {
		logLine("Parameter Store's answer holds no value.")
	}
	return value, ok
}

func listParameterKeys() ([]string, bool) {
	// Parameter Store lists at most ten parameters for each call, and NextToken names the next page.
	var names []string
	request := "{\"Path\":" + quote(vmParameterPath) + "}"
	for {
		page, ok := awsAPI("ssm", "AmazonSSM.GetParametersByPath", request)
		if !ok {
			return nil, false
		}
		start, ok := DocumentStart(page)
		if !ok {
			logLine("Parameter Store's page is no JSON object.")
			return nil, false
		}
		parameters, ok := memberValue(page, start, "Parameters")
		if !ok {
			logLine("Parameter Store's page holds no parameters.")
			return nil, false
		}
		items, ok := ItemStarts(page, parameters)
		if !ok {
			logLine("Parameter Store's parameters are no JSON array.")
			return nil, false
		}
		for _, item := range items {
			name, ok := memberText(page, item, "Name")
			if !ok {
				logLine("A parameter of Parameter Store's page has no name.")
				return nil, false
			}
			names = append(names, strings.TrimPrefix(name, vmParameterPath))
		}
		next, found := memberValue(page, start, "NextToken")
		if !found || byteAt(page, next) == 'n' {
			return names, true
		}
		token, ok := StringAt(page, next)
		if !ok {
			logLine("Parameter Store's NextToken is no string.")
			return nil, false
		}
		request = "{\"Path\":" + quote(vmParameterPath) + ",\"NextToken\":" + quote(token) + "}"
	}
}

// secretStoreKey is a letter or a digit followed by letters, digits, ".", "_", and "-", so it holds
// no "/" and begins with no ".".
var secretStoreKey = regexp.MustCompile(`\A[A-Za-z0-9][A-Za-z0-9._-]*\z`)

// IsSecretStoreKey reports whether key names a file in the secret store.
func IsSecretStoreKey(key string) bool {
	return secretStoreKey.MatchString(key)
}

// StorePendingSecrets stores each member of pending, a JSON object of strings, in the file of the
// secret store's directory that its key names. It checks every member before it writes a file.
func StorePendingSecrets(directory string, pending string) bool {
	start, ok := DocumentStart(pending)
	var entries []Entry
	if ok {
		entries, ok = ReadEntries(pending, start)
	}
	for _, entry := range entries {
		_, isString := StringAt(pending, entry.Start)
		if ok = IsSecretStoreKey(entry.Key) && isString; !ok {
			break
		}
	}
	if !ok {
		logLine("pending-secrets is no JSON object of strings whose keys each match " + secretStoreKey.String() + ".")
		return false
	}
	for _, entry := range entries {
		value, _ := StringAt(pending, entry.Start)
		// A new file beside the stored one takes its place by rename, so a reader sees the old file or the
		// new one.
		path := directory + "/" + entry.Key
		if !writeFile(path+".new", value) || !rename(path+".new", path) {
			return false
		}
	}
	return true
}
