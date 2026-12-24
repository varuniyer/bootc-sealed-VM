// Command make-image-data runs in the image-data stage. It makes the image's skeleton directories under /image and,
// with mke2fs, the empty filesystem that becomes /var.
package main

import (
	"compress/gzip"
	"errors"
	"io"
	"os"
	"os/exec"

	"commands/execute"
)

var (
	image      = "/image"
	filesystem = "/var.ext4"
)

// dataDirectory holds the compressed filesystem in the image.
const dataDirectory = "usr/share/erofs-verity-image"

func makeData() error {
	for name, mode := range map[string]os.FileMode{
		dataDirectory: 0o755, "dev": 0o755, "proc": 0o755, "sys": 0o755, "run": 0o755, "var": 0o755, "boot": 0o755,
		"root": 0o700, "tmp": os.ModeSticky | 0o777,
	} {
		directory := image + "/" + name
		if err := os.MkdirAll(directory, 0o755); err != nil {
			return err
		}
		// MkdirAll's mode loses the umask's bits and the sticky bit.
		if err := os.Chmod(directory, mode); err != nil {
			return err
		}
	}
	if err := execute.Run(exec.Command("mke2fs", "-q", "-t", "ext4", "-b", "4096", "-I", "256", "-i", "16384", "-O", "metadata_csum,metadata_csum_seed",
		"-J", "size=128", "-E", "lazy_itable_init=0,lazy_journal_init=0,nodiscard", filesystem, "512M")); err != nil {
		return err
	}
	uncompressed, err := os.Open(filesystem)
	if err != nil {
		return err
	}
	defer uncompressed.Close()
	archive, err := os.Create(image + "/" + dataDirectory + "/var.ext4.gz")
	if err != nil {
		return err
	}
	defer archive.Close()
	compressor, err := gzip.NewWriterLevel(archive, gzip.BestCompression)
	if err != nil {
		return err
	}
	_, err = io.Copy(compressor, uncompressed)
	return errors.Join(err, compressor.Close(), archive.Close())
}

func main() {
	if err := makeData(); err != nil {
		os.Stderr.WriteString("make-image-data: " + err.Error() + "\n")
		os.Exit(1)
	}
}
