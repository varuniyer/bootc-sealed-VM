package commands

import (
	"errors"
	"io"
	"io/fs"
	"net/http"
	"os"
	"os/exec"
	"syscall"
	"time"
)

var now = time.Now

var pause = time.Sleep

// httpClient uses no proxy and follows no redirect. Its time limit fails a request that would otherwise keep
// the boot waiting on a peer that holds the connection open without replying.
var httpClient = &http.Client{
	Timeout:       30 * time.Second,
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

var fileExists = func(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

var fileHoldsBytes = func(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Size() > 0
}

var createDirectoryTree = func(path string) bool {
	return os.MkdirAll(path, 0o777) == nil
}

// installSecretFile replaces path with a new file of mode 0400 that holds contents and belongs to the
// user and group numbered owner.
var installSecretFile = func(path string, contents string, owner int) bool {
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return false
	}
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return false
	}
	_, writeErr := file.WriteString(contents)
	// The chmod of a file that another user owns requires CAP_FOWNER.
	return errors.Join(writeErr, file.Chown(owner, owner), file.Chmod(0o400), file.Close()) == nil
}

var changeOwner = func(path string, owner int) bool {
	return syscall.Chown(path, owner, owner) == nil
}

var symlink = func(target string, path string) bool {
	return os.Symlink(target, path) == nil
}

// A new file outlasts a power loss only once both it and its directory are on the disk.
var syncDirectory = func(path string) bool {
	entries, err := os.ReadDir(path)
	if err != nil {
		return false
	}
	paths := []string{path}
	for _, entry := range entries {
		paths = append(paths, path+"/"+entry.Name())
	}
	for _, synced := range paths {
		file, err := os.Open(synced)
		if err != nil {
			return false
		}
		if errors.Join(file.Sync(), file.Close()) != nil {
			logLine("Writing " + synced + " to the disk failed.")
			return false
		}
	}
	return true
}
