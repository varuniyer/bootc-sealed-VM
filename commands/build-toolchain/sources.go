package main

import (
	"cmp"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"commands"
	"commands/execute"
	"commands/fetch"
	"commands/signed"
	"commands/versionlist"
)

// source is one upstream release: index lists releases, listed's first group matches a version, address fills in url,
// keys names a file of signing-keys, signature is an extension, "tar", "checksums", or "tag", and topDirectory
// is set for an archive whose top directory differs from the name and version.
type source struct {
	name, index, listed, url, keys, signature string
	topDirectory                              *string
}

// releaseNumber matches the digits and dots of a release's version, and versionPattern adds OpenSSH's patch number.
const (
	releaseNumber  = `[0-9]+(?:\.[0-9]+)*`
	versionPattern = releaseNumber + `(?:p[0-9]+)?`
)

const gnu = "https://mirrors.kernel.org/gnu/"

// listedPattern matches a link to the file of a release, whose name has {version} where the version stands.
func listedPattern(name string) string {
	return `href="[^"]*?` + strings.Replace(regexp.QuoteMeta(name), `\{version\}`, "("+versionPattern+`)`, 1) + `"`
}

// indexedSource is a release whose file lies under its index.
func indexedSource(name, index, listed, file, keys, signature string) source {
	return source{name: name, index: index, listed: listed, url: index + file, keys: keys, signature: signature}
}

// gnuSource is a release of the GNU project, which its mirror lists in the directory of the project's name.
func gnuSource(name, extension string) source {
	file := name + "-{version}.tar." + extension
	return indexedSource(name, gnu+name+"/", listedPattern(file), file, name+".asc", ".sig")
}

// githubSource is the latest release on GitHub, whose tag is the prefix and the version.
func githubSource(name, repository, prefix, archive, keys, signature string) source {
	return source{name: name, index: "https://api.github.com/repos/" + repository + "/releases/latest",
		listed: `"tag_name": *"` + prefix + "(" + releaseNumber + `)"`,
		url:    "https://github.com/" + repository + "/releases/download/" + prefix + "{version}/" + archive, keys: keys, signature: signature}
}

// gnupgSource is a release of the GnuPG project's libraries or programs.
func gnupgSource(name string) source {
	file := name + "-{version}.tar.bz2"
	return indexedSource(name, "https://gnupg.org/ftp/gcrypt/"+name+"/", listedPattern(file), file, "gnupg.asc", ".sig")
}

const kernelOrg = "https://mirrors.edge.kernel.org/pub/"

var sources = []source{
	{name: "linux", index: "https://www.kernel.org/releases.json", url: "https://cdn.kernel.org/pub/linux/kernel/v{major}.x/linux-{version}.tar.xz",
		keys: "linux.asc", signature: "tar"},
	gnuSource("binutils", "xz"),
	gnuSource("gmp", "xz"),
	gnuSource("mpfr", "xz"),
	gnuSource("mpc", "xz"),
	indexedSource("gcc", gnu+"gcc/", `href="gcc-(`+releaseNumber+`)/"`, "gcc-{version}/gcc-{version}.tar.xz", "gcc.asc", ".sig"),
	gnuSource("glibc", "xz"),
	gnuSource("m4", "xz"),
	gnuSource("bash", "gz"),
	gnuSource("coreutils", "xz"),
	gnuSource("diffutils", "xz"),
	gnuSource("findutils", "xz"),
	gnuSource("gawk", "xz"),
	gnuSource("grep", "xz"),
	gnuSource("gzip", "xz"),
	gnuSource("make", "gz"),
	gnuSource("sed", "xz"),
	gnuSource("tar", "xz"),
	githubSource("xz", "tukaani-project/xz", "v", "xz-{version}.tar.xz", "xz.asc", ".sig"),
	indexedSource("e2fsprogs", kernelOrg+"linux/kernel/people/tytso/e2fsprogs/", `href="v(`+releaseNumber+`)/"`,
		"v{version}/e2fsprogs-{version}.tar.xz", "e2fsprogs.asc", "tar"),

	gnuSource("bison", "xz"),
	gnuSource("bc", "gz"),
	gnuSource("autoconf", "xz"),
	gnuSource("automake", "xz"),
	gnuSource("libtool", "xz"),
	gnuSource("mtools", "gz"),
	githubSource("flex", "westes/flex", "v", "flex-{version}.tar.gz", "flex.asc", ".sig"),
	githubSource("zlib", "madler/zlib", "v", "zlib-{version}.tar.xz", "zlib.asc", ".asc"),
	indexedSource("bzip2", "https://sourceware.org/pub/bzip2/", listedPattern("bzip2-{version}.tar.gz"), "bzip2-{version}.tar.gz", "bzip2.asc", ".sig"),
	githubSource("zstd", "facebook/zstd", "v", "zstd-{version}.tar.gz", "zstd.asc", ".sig"),
	{name: "perl", index: "https://fastapi.metacpan.org/v1/release/perl", keys: "cpan.asc", signature: "checksums"},
	githubSource("openssl", "openssl/openssl", "openssl-", "openssl-{version}.tar.gz", "openssl.asc", ".asc"),
	{name: "python", index: "https://www.python.org/ftp/python/", listed: `href="(3\.13\.[0-9]+)/"`,
		url: "https://www.python.org/ftp/python/{version}/Python-{version}.tar.xz", keys: "python.asc", signature: ".asc", topDirectory: new("Python-{version}")},
	indexedSource("elfutils", "https://sourceware.org/elfutils/ftp/", `href="([0-9]+\.[0-9]+)/"`, "{version}/elfutils-{version}.tar.bz2", "elfutils.asc", ".sig"),
	indexedSource("kmod", kernelOrg+"linux/utils/kernel/kmod/", listedPattern("kmod-{version}.tar.xz"), "kmod-{version}.tar.xz", "kmod.asc", "tar"),
	// A tag of a release candidate or of a series still in development has a suffix.
	{name: "util-linux", index: "https://api.github.com/repos/util-linux/util-linux/tags", listed: `"name": *"v([0-9]+(?:\.[0-9]+)+)"`,
		url: kernelOrg + "linux/utils/util-linux/v{series}/util-linux-{version}.tar.xz", keys: "util-linux.asc", signature: "tar"},
	githubSource("pcre2", "PCRE2Project/pcre2", "pcre2-", "pcre2-{version}.tar.bz2", "pcre2.asc", ".sig"),
	githubSource("libsepol", "SELinuxProject/selinux", "v", "libsepol-{version}.tar.gz", "selinux.asc", ".asc"),
	githubSource("libselinux", "SELinuxProject/selinux", "v", "libselinux-{version}.tar.gz", "selinux.asc", ".asc"),
	githubSource("policycoreutils", "SELinuxProject/selinux", "v", "policycoreutils-{version}.tar.gz", "selinux.asc", ".asc"),
	indexedSource("pkg-config", "https://pkgconfig.freedesktop.org/releases/", listedPattern("pkg-config-{version}.tar.gz"), "pkg-config-{version}.tar.gz",
		"pkg-config.asc", ".asc"),
	indexedSource("erofs-utils", "https://git.kernel.org/pub/scm/linux/kernel/git/xiang/erofs-utils.git", `refs/tags/v(`+releaseNumber+`)\n`,
		"", "erofs-utils.asc", "tag"),
	githubSource("dosfstools", "dosfstools/dosfstools", "v", "dosfstools-{version}.tar.gz", "dosfstools.asc", ".sig"),
	{name: "curl", index: "https://curl.se/download.html", listed: listedPattern("curl-{version}.tar.xz"),
		url: "https://curl.se/download/curl-{version}.tar.xz", keys: "curl.asc", signature: ".asc"},
	indexedSource("git", kernelOrg+"software/scm/git/", listedPattern("git-{version}.tar.xz"), "git-{version}.tar.xz", "git.asc", "tar"),
	indexedSource("openssh", "https://cdn.openbsd.org/pub/OpenBSD/OpenSSH/portable/", listedPattern("openssh-{version}.tar.gz"), "openssh-{version}.tar.gz",
		"openssh.asc", ".asc"),
	gnupgSource("libgpg-error"),
	gnupgSource("libgcrypt"),
	gnupgSource("libassuan"),
	gnupgSource("libksba"),
	gnupgSource("npth"),
	gnupgSource("gnupg"),
}

// newest returns the largest version that pattern's first group matches in the listing.
func newest(listing, pattern string) (string, bool) {
	var versions []string
	for _, match := range regexp.MustCompile(pattern).FindAllStringSubmatch(listing, -1) {
		versions = append(versions, match[1])
	}
	if len(versions) == 0 {
		return "", false
	}
	return slices.MaxFunc(versions, func(a, b string) int {
		separates := func(r rune) bool { return r == '.' || r == 'p' }
		return slices.CompareFunc(strings.FieldsFunc(a, separates), strings.FieldsFunc(b, separates), func(m, n string) int {
			first, _ := strconv.Atoi(m)
			second, _ := strconv.Atoi(n)
			return cmp.Compare(first, second)
		})
	}), true
}

// newestVersion returns the newest release of the source from its index's answer.
func (s source) newestVersion(answer string) (string, bool) {
	var version string
	var ok bool
	if s.name == "linux" {
		version, ok = commands.NewestKernel(answer)
	} else {
		version, ok = newest(answer, s.listed)
	}
	// A version reaches a URL and a directory name, so it holds digits and dots alone, and OpenSSH's patch number.
	return version, ok && regexp.MustCompile(`\A`+versionPattern+`\z`).MatchString(version)
}

// address returns the archive's URL for the version, where {version} stands for it, {major} for its first number,
// and {series} for its first two.
func (s source) address(version string) string {
	major, rest, _ := strings.Cut(version, ".")
	minor, _, _ := strings.Cut(rest, ".")
	return strings.NewReplacer("{version}", version, "{major}", major, "{series}", major+"."+minor).Replace(s.url)
}

// taggedCommit returns the commit that a tag object of the name tags.
func taggedCommit(text, tag string) (string, bool) {
	header, _, _ := strings.Cut(text, "\n\n")
	match := regexp.MustCompile(`\Aobject ([0-9a-f]{40})\ntype commit\ntag ` + regexp.QuoteMeta(tag) + `\n`).FindStringSubmatch(header + "\n")
	if match == nil {
		return "", false
	}
	return match[1], true
}

var perlDownload = regexp.MustCompile(`"download_url" *: *"https://cpan\.metacpan\.org/authors/id/([A-Z])/([A-Z]{2})/([A-Z]+)/perl-(5\.[0-9]*[02468]\.[0-9]+)\.tar\.gz"`)

// checkCPANEntry fails unless CPAN's checksum list states the file's SHA-256 under its name and author.
func checkCPANEntry(list, author, name, file string) error {
	_, entry, found := strings.Cut(list, "\n  '"+name+"' => {\n")
	entry, _, closed := strings.Cut(entry, "\n  }")
	if !found || !closed || !strings.Contains(entry, "'cpan_path' => '"+author+"'") {
		return errors.New("the signed CHECKSUMS lacks " + name + " of " + author)
	}
	sum, err := signed.SHA256(file)
	if err != nil {
		return err
	}
	if !strings.Contains(entry, "'sha256' => '"+sum+"'") {
		return errors.New(name + " differs from the hash in the signed CHECKSUMS")
	}
	return nil
}

// newestRelease is the newest release that a source's index names. Only Perl's names an upload to PAUSE.
type newestRelease struct {
	version, address string
	perl             *perlUpload
}

// perlUpload is the uploading PAUSE account's directory, the archive's name, and the signed CHECKSUMS there.
type perlUpload struct{ author, archive, checksums string }

func (s source) fetchNewestRelease() (newestRelease, error) {
	var answer string
	var err error
	if s.signature == "tag" {
		answer, err = execute.Output(exec.Command("git", "ls-remote", "--tags", "--refs", s.url))
	} else {
		answer, err = fetch.Text(s.index)
	}
	if err != nil {
		return newestRelease{}, err
	}
	if s.signature == "checksums" {
		// The answer names a release's upload to a PAUSE account. PAUSE signs the CHECKSUMS of every account, so the
		// list vouches for the upload, and the release managers' accounts here vouch for the uploader.
		match := perlDownload.FindStringSubmatch(answer)
		if match == nil || !slices.Contains([]string{"BOOK", "HAARG", "LEONT", "PEVANS", "SHAY"}, match[3]) {
			return newestRelease{}, errors.New("MetaCPAN must name a stable Perl of a release manager")
		}
		author, archive := match[1]+"/"+match[2]+"/"+match[3], "perl-"+match[4]+".tar.gz"
		base := "https://www.cpan.org/authors/id/" + author + "/"
		return newestRelease{match[4], base + archive, &perlUpload{author, archive, base + "CHECKSUMS"}}, nil
	}
	version, ok := s.newestVersion(answer)
	if !ok {
		return newestRelease{}, errors.New(s.index + " must name a release of " + s.name)
	}
	return newestRelease{version: version, address: s.address(version)}, nil
}

// versionSuffix ends the name of the file beside each source's tree that states its version.
const versionSuffix = ".version"

// fetchSources downloads and unpacks the newest release of each source as outputDirectory/<name>. A
// signature covers only the contents, so the archive must hold the directory of its release.
func fetchSources(keysDirectory, outputDirectory string) error {
	for _, s := range sources {
		tree := filepath.Join(outputDirectory, s.name)
		if _, err := os.Stat(tree); err == nil {
			continue
		}
		work, err := os.MkdirTemp(outputDirectory, "unpack")
		if err != nil {
			return err
		}
		keyFile := filepath.Join(keysDirectory, s.keys)
		fetched, err := s.fetchNewestRelease()
		if err != nil {
			return err
		}
		version := fetched.version
		var archive string
		if perl := fetched.perl; perl != nil {
			archive = filepath.Join(work, perl.archive)
			list, checked := filepath.Join(work, "CHECKSUMS"), filepath.Join(work, "checked")
			if err := fetch.ToDirectory(work, fetched.address, perl.checksums); err != nil {
				return err
			}
			if err := signed.Cleartext(keyFile, list, checked); err != nil {
				return err
			}
			content, err := os.ReadFile(checked)
			if err != nil {
				return err
			}
			if err := checkCPANEntry(string(content), perl.author, perl.archive, archive); err != nil {
				return err
			}
		} else {
			address := fetched.address
			switch s.signature {
			case "tar":
				archive, err = signed.Tar(keyFile, address, work)
			case "tag":
				clone, tag := filepath.Join(work, "clone"), "v"+version
				if err := execute.Run(exec.Command("git", "clone", "-q", "--depth", "1", "--branch", tag, address, clone)); err != nil {
					return err
				}
				object, err := execute.Output(exec.Command("git", "-C", clone, "cat-file", "tag", tag))
				if err != nil {
					return err
				}
				const begin = "-----BEGIN PGP SIGNATURE-----"
				text, armor, found := strings.Cut(object, begin)
				if !found {
					return errors.New("the tag " + tag + " must carry a signature")
				}
				payload := filepath.Join(work, "tag")
				if err := errors.Join(os.WriteFile(payload, []byte(text), 0o644), os.WriteFile(payload+".asc", []byte(begin+armor), 0o644)); err != nil {
					return err
				}
				if err := signed.Detached(keyFile, payload+".asc", payload); err != nil {
					return err
				}
				commit, ok := taggedCommit(text, tag)
				if !ok {
					return errors.New("the signed tag must be the tag " + tag + " of a commit")
				}
				archive = filepath.Join(work, s.name+"-"+version+".tar")
				if err := execute.Run(exec.Command("git", "-C", clone, "archive", "--prefix="+s.name+"-"+version+"/", "-o", archive, commit)); err != nil {
					return err
				}
			default:
				archive = filepath.Join(work, filepath.Base(address))
				if err = fetch.ToDirectory(work, address, address+s.signature); err == nil {
					err = signed.Detached(keyFile, archive+s.signature, archive)
				}
			}
		}
		if err != nil {
			return err
		}
		fmt.Println(s.name, version)
		if err := execute.Run(exec.Command("tar", "-C", work, "-xf", archive, "--no-same-owner")); err != nil {
			return err
		}
		unpacked := s.name + "-" + version
		if s.topDirectory != nil {
			unpacked = strings.Replace(*s.topDirectory, "{version}", version, 1)
		}
		if err := os.Rename(filepath.Join(work, unpacked), tree); err != nil {
			return err
		}
		if err := os.WriteFile(tree+versionSuffix, []byte(versionlist.Line(versionlist.BuilderKeyword, s.name, version)), 0o644); err != nil {
			return err
		}
		if err := os.RemoveAll(work); err != nil {
			return err
		}
	}
	return nil
}
