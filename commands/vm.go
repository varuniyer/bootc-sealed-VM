package commands

import (
	"regexp"
	"strings"
)

// vmParameterPath is the path of the VM's Parameter Store keys, which the vm-resources commands write.
const vmParameterPath = "/bootc-vm/"

// isConfigText reports whether text is printable ASCII without a quotation mark or a backslash,
// which curl's configuration takes as written between quotation marks.
func isConfigText(text string) bool {
	return isPrintable(text) && !strings.ContainsAny(text, "\"\\")
}

// AwsCredentials returns the lines of curl's configuration that sign a request with the role's
// credentials in answer, IMDS's JSON object with AccessKeyId, SecretAccessKey, and Token.
func AwsCredentials(answer string) (string, bool) {
	start, ok := DocumentStart(answer)
	if !ok {
		return "", false
	}
	accessKeyID, ok := memberText(answer, start, "AccessKeyId")
	if !ok || !isConfigText(accessKeyID) {
		return "", false
	}
	secretAccessKey, ok := memberText(answer, start, "SecretAccessKey")
	if !ok || !isConfigText(secretAccessKey) {
		return "", false
	}
	token, ok := memberText(answer, start, "Token")
	if !ok || !isConfigText(token) {
		return "", false
	}
	return "user = \"" + accessKeyID + ":" + secretAccessKey + "\"\nheader = \"X-Amz-Security-Token: " + token + "\"\n", true
}

// EcrAuth returns the auth.json that logs in to the registry of answer, ECR's answer to
// GetAuthorizationToken, whose first authorizationData item holds the registry's proxyEndpoint
// and its authorizationToken.
func EcrAuth(answer string) (string, bool) {
	start, ok := DocumentStart(answer)
	if !ok {
		return "", false
	}
	data, ok := memberValue(answer, start, "authorizationData")
	if !ok {
		return "", false
	}
	items, ok := ItemStarts(answer, data)
	if !ok || len(items) == 0 {
		return "", false
	}
	endpoint, ok := memberText(answer, items[0], "proxyEndpoint")
	if !ok {
		return "", false
	}
	token, ok := memberText(answer, items[0], "authorizationToken")
	if !ok {
		return "", false
	}
	return "{\"auths\":{" + quote(strings.TrimPrefix(endpoint, "https://")) + ":{\"auth\":" + quote(token) + "}}}\n", true
}

// FetchParameter writes the value of the VM's Parameter Store key to standard output, and with
// the empty key, which Parameter Store never holds, each key on a line of its own.
func FetchParameter(key string) bool {
	if key != "" {
		if !isPrintable(key) {
			logLine("A Parameter Store key is not printable ASCII.")
			return false
		}
		answer, ok := awsAPI("ssm", "AmazonSSM.GetParameter", "{\"Name\":"+quote(vmParameterPath+key)+",\"WithDecryption\":true}")
		if !ok {
			return false
		}
		start, ok := DocumentStart(answer)
		if !ok {
			logLine("Parameter Store's answer is no JSON object.")
			return false
		}
		parameter, ok := memberValue(answer, start, "Parameter")
		if !ok {
			logLine("Parameter Store's answer holds no parameter.")
			return false
		}
		value, ok := memberText(answer, parameter, "Value")
		if !ok {
			logLine("Parameter Store's answer holds no value.")
			return false
		}
		return writeStdout(value)
	}
	// Parameter Store lists at most ten parameters for each call, and NextToken names the next page.
	var names []byte
	request := "{\"Path\":" + quote(vmParameterPath) + "}"
	for {
		page, ok := awsAPI("ssm", "AmazonSSM.GetParametersByPath", request)
		if !ok {
			return false
		}
		start, ok := DocumentStart(page)
		if !ok {
			logLine("Parameter Store's page is no JSON object.")
			return false
		}
		parameters, ok := memberValue(page, start, "Parameters")
		if !ok {
			logLine("Parameter Store's page holds no parameters.")
			return false
		}
		items, ok := ItemStarts(page, parameters)
		if !ok {
			logLine("Parameter Store's parameters are no JSON array.")
			return false
		}
		for _, item := range items {
			name, ok := memberText(page, item, "Name")
			if !ok {
				logLine("A parameter of Parameter Store's page has no name.")
				return false
			}
			names = append(names, strings.TrimPrefix(name, vmParameterPath)+"\n"...)
		}
		next, found := memberValue(page, start, "NextToken")
		if !found || byteAt(page, next) == 'n' {
			return writeStdout(string(names))
		}
		token, ok := StringAt(page, next)
		if !ok {
			logLine("Parameter Store's NextToken is no string.")
			return false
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
		if !replaceFile(directory+"/"+entry.Key, value) {
			return false
		}
	}
	return true
}

// PresharedKeyPrefix begins the name of each file in the secret store that holds a device's
// preshared key.
const PresharedKeyPrefix = "wireguard-preshared-key-"

// DevicePresharedKeys returns a JSON object of each device's name to its preshared key, which the
// secret store's directory holds, for each device that devices, the wireguard-devices parameter,
// lists. It removes the preshared key of every device that devices does not list.
func DevicePresharedKeys(directory string, devices string) (string, bool) {
	start, ok := DocumentStart(devices)
	var entries []Entry
	if ok {
		entries, ok = ReadEntries(devices, start)
	}
	if !ok {
		logLine("The wireguard-devices parameter is no JSON object.")
		return "", false
	}
	names, ok := listDirectory(directory)
	if !ok {
		return "", false
	}
	keys := []byte("{")
	for _, name := range names {
		device, found := strings.CutPrefix(name, PresharedKeyPrefix)
		if !found {
			continue
		}
		path := directory + "/" + name
		_, listed := EntryStart(entries, device)
		if !listed {
			if !removeFile(path) {
				return "", false
			}
			continue
		}
		key, ok := readFile(path)
		if !ok {
			return "", false
		}
		if !isPrintable(key) {
			logLine("The preshared key of " + quote(device) + " is not printable ASCII.")
			return "", false
		}
		if len(keys) > 1 {
			keys = append(keys, ',')
		}
		keys = append(keys, quote(device)+":"+quote(key)...)
	}
	return string(append(keys, "}\n"...)), true
}
