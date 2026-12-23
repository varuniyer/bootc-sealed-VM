package commands

import (
	"errors"
	"io"
	"net/http"
	"os"
	"os/exec"
	"time"
)

var now = time.Now

var pause = time.Sleep

// httpClient uses no proxy and follows no redirect.
var httpClient = &http.Client{
	Transport:     &http.Transport{},
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

var httpSend = func(request *http.Request) (status int, body string, err error) {
	response, err := httpClient.Do(request)
	if err != nil {
		return 0, "", err
	}
	defer response.Body.Close()
	data, err := io.ReadAll(response.Body)
	return response.StatusCode, string(data), err
}

var runCommand = func(commandLine []string) bool {
	command := exec.Command(commandLine[0], commandLine[1:]...)
	command.Stdout, command.Stderr = os.Stdout, os.Stderr
	err := command.Run()
	// Only a command that started writes its own error.
	var exit *exec.ExitError
	if err != nil && !errors.As(err, &exit) {
		logLine(err.Error())
	}
	return err == nil
}

var symlink = func(target string, path string) bool {
	return os.Symlink(target, path) == nil
}
