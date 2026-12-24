// Package fetch downloads over HTTP and repeats a failed download.
package fetch

import (
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"
)

var pause = time.Sleep

// get passes the body of a successful answer to read, and tries up to four times. Any failure and any status but
// 200 repeats the request, because statuses like 618 pass with a second request.
func get(url string, read func(io.Reader) error) error {
	var failure error
	for attempt := range 4 {
		if attempt > 0 {
			pause(time.Second << (attempt - 1))
		}
		response, err := http.Get(url)
		if err == nil {
			if response.StatusCode == http.StatusOK {
				err = read(response.Body)
			} else {
				err = fmt.Errorf("%s answered %s", url, response.Status)
			}
			response.Body.Close()
		}
		if failure = err; failure == nil {
			return nil
		}
	}
	return failure
}

// Text downloads the URL's content.
func Text(url string) (string, error) {
	var content strings.Builder
	err := get(url, func(body io.Reader) error {
		content.Reset()
		_, err := io.Copy(&content, body)
		return err
	})
	return content.String(), err
}

// File downloads the URL's content to destination.
func File(url, destination string) error {
	return get(url, func(body io.Reader) error {
		file, err := os.Create(destination)
		if err != nil {
			return err
		}
		_, err = io.Copy(file, body)
		if closeError := file.Close(); err == nil {
			err = closeError
		}
		return err
	})
}

// ToDirectory downloads each URL's content to the file of the URL's last element in directory.
func ToDirectory(directory string, urls ...string) error {
	for _, url := range urls {
		if err := File(url, filepath.Join(directory, path.Base(url))); err != nil {
			return err
		}
	}
	return nil
}
