package commands

import (
	"errors"
	"io"
	"net/http"
	"os"
	"os/exec"
	"syscall"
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

var commandOutput = func(commandLine []string) (string, bool) {
	command := exec.Command(commandLine[0], commandLine[1:]...)
	command.Stderr = os.Stderr
	output, err := command.Output()
	return string(output), err == nil
}

var fileHoldsBytes = func(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Size() > 0
}

var changeOwner = func(path string, owner int) bool {
	return syscall.Chown(path, owner, owner) == nil
}

var symlink = func(target string, path string) bool {
	return os.Symlink(target, path) == nil
}
