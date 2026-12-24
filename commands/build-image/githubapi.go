package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	"commands"
)

const githubAPI = "https://api.github.com/repos/"

// sendGitHub sends one request to GitHub and returns the answer's status and body. The token reaches only the
// request's Authorization header, and Go drops it on a redirect to another domain.
var sendGitHub = func(token, method, url, contentType string, body []byte) (int, []byte, error) {
	request, err := http.NewRequest(method, url, bytes.NewReader(body))
	if err != nil {
		return 0, nil, err
	}
	accept := "application/vnd.github+json"
	// GitHub answers an asset's URL with the asset's bytes only under this type.
	if method == http.MethodGet && strings.Contains(url, "/releases/assets/") {
		accept = "application/octet-stream"
	}
	for name, value := range map[string]string{"Authorization": "Bearer " + token, "Accept": accept, "Content-Type": contentType, "X-GitHub-Api-Version": "2022-11-28"} {
		if value != "" {
			request.Header.Set(name, value)
		}
	}
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		return 0, nil, err
	}
	defer response.Body.Close()
	answer, err := io.ReadAll(response.Body)
	return response.StatusCode, answer, err
}

// fetchGitHubWithStatus is sendGitHub for a request whose answer must have the status.
func fetchGitHubWithStatus(token, method, url, contentType string, body []byte, status int) (string, error) {
	got, answer, err := sendGitHub(token, method, url, contentType, body)
	if err != nil {
		return "", err
	}
	if got != status {
		return "", fmt.Errorf("GitHub answered %s %s with %d: %s", method, url, got, answer)
	}
	return string(answer), nil
}

// githubRelease is what the build reads of the GitHub repository's latest release.
type githubRelease struct{ tag, inputs string }

// textMember returns the text of the string member of the JSON object that starts at s[start].
func textMember(s string, start int, key string) (string, error) {
	entries, ok := commands.ReadEntries(s, start)
	if ok {
		var at int
		if at, ok = commands.EntryStart(entries, key); ok {
			var text string
			if text, ok = commands.StringAt(s, at); ok {
				return text, nil
			}
		}
	}
	return "", errors.New("GitHub's answer holds no " + key)
}

// fetchLatestRelease returns the release that GitHub names as latest, with its inputsFile, and false where the
// GitHub repository has yet to publish one.
func fetchLatestRelease(token, repository string) (githubRelease, bool, error) {
	status, answer, err := sendGitHub(token, http.MethodGet, githubAPI+repository+"/releases/latest", "", nil)
	if err != nil || status == http.StatusNotFound {
		return githubRelease{}, false, err
	}
	text := string(answer)
	start, whole := commands.DocumentStart(text)
	if status != http.StatusOK || !whole {
		return githubRelease{}, false, fmt.Errorf("GitHub answered the latest release with %d: %s", status, answer)
	}
	var release githubRelease
	if release.tag, err = textMember(text, start, "tag_name"); err != nil {
		return githubRelease{}, false, err
	}
	entries, _ := commands.ReadEntries(text, start)
	at, ok := commands.EntryStart(entries, "assets")
	var assets []int
	if ok {
		assets, ok = commands.ItemStarts(text, at)
	}
	if !ok {
		return githubRelease{}, false, errors.New("GitHub's answer holds no assets")
	}
	for _, asset := range assets {
		name, err := textMember(text, asset, "name")
		if err != nil {
			return githubRelease{}, false, err
		}
		if name != inputsFile {
			continue
		}
		url, err := textMember(text, asset, "url")
		if err != nil {
			return githubRelease{}, false, err
		}
		release.inputs, err = fetchGitHubWithStatus(token, http.MethodGet, url, "", nil, http.StatusOK)
		return release, true, err
	}
	return githubRelease{}, false, errors.New("the release " + release.tag + " holds no " + inputsFile)
}

// createRelease publishes a release of the commit under the tag, with inputsFile as its asset. It stays a draft until
// GitHub holds the asset, so each published release holds its asset.
func createRelease(token, repository, tag, commit, notes, inputs string) error {
	body := []byte(`{"draft":true,"tag_name":`)
	body = commands.AppendQuoted(body, tag)
	body = commands.AppendQuoted(append(body, `,"name":`...), tag)
	body = commands.AppendQuoted(append(body, `,"target_commitish":`...), commit)
	body = commands.AppendQuoted(append(body, `,"body":`...), notes)
	answer, err := fetchGitHubWithStatus(token, http.MethodPost, githubAPI+repository+"/releases", "application/json", append(body, '}'), http.StatusCreated)
	if err != nil {
		return err
	}
	start, whole := commands.DocumentStart(answer)
	if !whole {
		return errors.New("GitHub's answer about the new release must be a JSON value")
	}
	releaseURL, err := textMember(answer, start, "url")
	if err != nil {
		return err
	}
	uploadURL, err := textMember(answer, start, "upload_url")
	if err != nil {
		return err
	}
	// upload_url ends with the template {?name,label}.
	uploadURL, _, _ = strings.Cut(uploadURL, "{")
	if _, err := fetchGitHubWithStatus(token, http.MethodPost, uploadURL+"?name="+inputsFile, "text/plain", []byte(inputs), http.StatusCreated); err != nil {
		return err
	}
	_, err = fetchGitHubWithStatus(token, http.MethodPatch, releaseURL, "application/json", []byte(`{"draft":false}`), http.StatusOK)
	return err
}
