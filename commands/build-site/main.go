// Command build-site renders the website in the working directory with Hugo, compiles its CV with TeX Live, and
// copies both to the site directory, with a gzip and a Brotli copy of each text file.
package main

import (
	"bytes"
	"compress/gzip"
	"crypto/sha512"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"commands/execute"
	"commands/fetch"
	"commands/signed"
	"commands/versionlist"
)

// texDirectory is where install-tl puts TeX Live.
const texDirectory = "/usr/local/texlive/site"

func run(name string, arguments ...string) error {
	return execute.Run(exec.Command(name, arguments...))
}

// renderAndCompress has Hugo write the site to public/ and writes the gzip and Brotli copies that Caddy's file server
// serves in place of each text file.
func renderAndCompress() error {
	if err := run("hugo", "build", "--minify"); err != nil {
		return err
	}
	return filepath.WalkDir("public", func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		// The LaTeX files that Hugo renders are the inputs of cv/CV.tex, which reads them from its own directory.
		if filepath.Ext(path) == ".tex" {
			return os.Rename(path, "cv/"+entry.Name())
		}
		if !slices.Contains([]string{".html", ".xml", ".css", ".js"}, filepath.Ext(path)) {
			return nil
		}
		content, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		var compressed bytes.Buffer
		// NewWriterLevel fails only for a level outside its range.
		writer, _ := gzip.NewWriterLevel(&compressed, gzip.BestCompression)
		_, err = writer.Write(content)
		if err := errors.Join(err, writer.Close(), os.WriteFile(path+".gz", compressed.Bytes(), 0o644)); err != nil {
			return err
		}
		return run("brotli", path)
	})
}

// installTeX installs TeX Live's newest release, whose installer and packages it takes only under TeX Live's
// signature.
func installTeX(keyFile string) error {
	// One mirror serves the installer, its checksum, its signature, and the packages, so they belong to one release.
	// The mirror is fixed because CTAN's redirector also picks mirrors whose certificates fail to verify.
	const repository = "https://mirrors.rit.edu/CTAN/systems/texlive/tlnet/"
	directory, err := os.MkdirTemp("", "texlive")
	if err != nil {
		return err
	}
	defer os.RemoveAll(directory)
	archive := filepath.Join(directory, "install-tl-unx.tar.gz")
	url := repository + "install-tl-unx.tar.gz"
	if err := fetch.ToDirectory(directory, url, url+".sha512", url+".sha512.asc"); err != nil {
		return err
	}
	if err := signed.Detached(keyFile, archive+".sha512.asc", archive+".sha512"); err != nil {
		return err
	}
	listed, err := os.ReadFile(archive + ".sha512")
	if err != nil {
		return err
	}
	content, err := os.ReadFile(archive)
	if err != nil {
		return err
	}
	if fields := strings.Fields(string(listed)); len(fields) == 0 || fields[0] != fmt.Sprintf("%x", sha512.Sum512(content)) {
		return errors.New(archive + " differs from its signed SHA-512")
	}
	profile := filepath.Join(directory, "profile")
	if err := os.WriteFile(profile, []byte("selected_scheme scheme-infraonly\nTEXDIR "+texDirectory+
		"\nbinary_aarch64-linux 1\noption_doc 0\noption_src 0\n"), 0o644); err != nil {
		return err
	}
	if err := run("tar", "-xf", archive, "-C", directory, "--strip-components=1"); err != nil {
		return err
	}
	// install-tl states whether it verified a signature of the repository that it installs from.
	report, err := execute.Output(exec.Command("perl", directory+"/install-tl", "--profile", profile, "--repository", repository, "--verify-downloads"))
	os.Stdout.WriteString(report)
	if err != nil {
		return err
	}
	if !strings.Contains(report, " (verified)") {
		return errors.New("install-tl verified no signature of " + repository)
	}
	// The packages are what the CV's document loads.
	return run(texDirectory+"/bin/aarch64-linux/tlmgr", "--require-verification", "install", "latex-bin", "luahbtex",
		"luaotfload", "fontspec", "geometry", "titlesec", "graphics", "graphics-cfg", "tools", "enumitem", "etoolbox",
		"hyperref", "bookmark", "ulem", "sourceserif", "amsfonts")
}

func build(keyFile, siteDirectory string) error {
	if err := renderAndCompress(); err != nil {
		return err
	}
	if err := installTeX(keyFile); err != nil {
		return err
	}
	// lualatex finds its helper programs through PATH.
	latex := exec.Command(texDirectory+"/bin/aarch64-linux/lualatex", "-interaction=nonstopmode", "-halt-on-error", "CV.tex")
	latex.Dir = "cv"
	latex.Env = append(os.Environ(), "PATH="+texDirectory+"/bin/aarch64-linux:"+os.Getenv("PATH"))
	if err := execute.Run(latex); err != nil {
		return err
	}
	if err := run("cp", "-a", "public/.", siteDirectory); err != nil {
		return err
	}
	lines, err := versionlist.ListPackageLines("website")
	if err != nil {
		return err
	}
	hugo, err := execute.Output(exec.Command("hugo", "version"))
	if err != nil {
		return err
	}
	// The line reads "hugo v<version>[+extended] <platform> ...".
	fields := strings.Fields(hugo)
	if len(fields) < 2 {
		return errors.New("hugo version printed " + hugo)
	}
	lines += versionlist.Line(versionlist.WebsiteKeyword, "Hugo", strings.SplitN(fields[1], "+", 2)[0])
	packages, err := execute.Output(exec.Command(texDirectory+"/bin/aarch64-linux/tlmgr", "info", "--only-installed", "--data", "name,localrev"))
	if err != nil {
		return err
	}
	for _, line := range strings.Fields(packages) {
		name, revision, _ := strings.Cut(line, ",")
		lines += versionlist.Line(versionlist.WebsiteKeyword, "TeXLive-"+name, revision)
	}
	if err := os.WriteFile(filepath.Join(siteDirectory, versionlist.WebsiteFile), []byte(lines), 0o644); err != nil {
		return err
	}
	return run("cp", "cv/CV.pdf", siteDirectory)
}

func main() {
	err := errors.New("usage: build-site <TeX Live key file> <site directory>")
	if len(os.Args) == 3 {
		err = build(os.Args[1], os.Args[2])
	}
	if err != nil {
		os.Stderr.WriteString("build-site: " + err.Error() + "\n")
		os.Exit(1)
	}
}
