package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestNewestAndAddress(t *testing.T) {
	release := gnuSource("make", "gz")
	version, ok := release.newestVersion(`<a href="make-4.4.1.tar.gz">x</a> <a href="make-4.4.tar.gz">y</a> <a href="make-4.10.tar.gz.sig">z</a> <a href="make-3.82.tar.gz">`)
	if !ok || version != "4.4.1" {
		t.Errorf("version = %q, %v", version, ok)
	}
	if got := release.address(version); got != "https://mirrors.kernel.org/gnu/make/make-4.4.1.tar.gz" {
		t.Errorf("address = %q", got)
	}
	for _, s := range sources {
		if s.name == "linux" {
			if got := s.address("7.3.11"); got != "https://cdn.kernel.org/pub/linux/kernel/v7.x/linux-7.3.11.tar.xz" {
				t.Errorf("linux address = %q", got)
			}
		}
		if s.name == "gcc" {
			if got := s.address("16.2.0"); got != "https://mirrors.kernel.org/gnu/gcc/gcc-16.2.0/gcc-16.2.0.tar.xz" {
				t.Errorf("gcc address = %q", got)
			}
		}
	}
}

func TestPatchNumberOrderAndSeries(t *testing.T) {
	if version, ok := newest(`href="openssh-9.9p2.tar.gz" href="openssh-10.6p1.tar.gz" href="openssh-10.6p2.tar.gz"`, listedPattern("openssh-{version}.tar.gz")); !ok || version != "10.6p2" {
		t.Errorf("version = %q, %v", version, ok)
	}
	for _, s := range sources {
		if s.name == "util-linux" {
			if version, ok := s.newestVersion(`[{"name": "v2.43-devel"}, {"name": "v2.42.4"}, {"name": "v2.42-rc2"}]`); !ok || version != "2.42.4" {
				t.Errorf("version = %q, %v", version, ok)
			}
			if got := s.address("2.42.4"); got != "https://mirrors.edge.kernel.org/pub/linux/utils/util-linux/v2.42/util-linux-2.42.4.tar.xz" {
				t.Errorf("address = %q", got)
			}
		}
	}
}

func TestCheckCPANEntry(t *testing.T) {
	file := filepath.Join(t.TempDir(), "perl-5.44.0.tar.gz")
	if err := os.WriteFile(file, []byte("abc"), 0o644); err != nil {
		t.Fatal(err)
	}
	// The SHA-256 of "abc", from FIPS 180-2's first example.
	const hash = "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad"
	entry := func(name, path, sum string) string {
		return "$cksum = {\n  '" + name + "' => {\n    'cpan_path' => '" + path + "',\n    'sha256' => '" + sum + "',\n  },\n};\n"
	}
	for _, c := range []struct {
		name, list string
		ok         bool
	}{
		{"listed", entry("perl-5.44.0.tar.gz", "L/LE/LEONT", hash), true},
		{"another author", entry("perl-5.44.0.tar.gz", "X/XY/XYZ", hash), false},
		{"another file", entry("perl-5.44.0.tar.gz.sigstore.json", "L/LE/LEONT", hash), false},
		{"another hash", entry("perl-5.44.0.tar.gz", "L/LE/LEONT", hash[1:]+"0"), false},
	} {
		if err := checkCPANEntry(c.list, "L/LE/LEONT", "perl-5.44.0.tar.gz", file); (err == nil) != c.ok {
			t.Errorf("%s: %v", c.name, err)
		}
	}
}

func TestPerlDownload(t *testing.T) {
	for answer, matches := range map[string]bool{
		`"download_url" : "https://cpan.metacpan.org/authors/id/L/LE/LEONT/perl-5.44.0.tar.gz",`: true,
		`"download_url" : "https://cpan.metacpan.org/authors/id/L/LE/LEONT/perl-5.45.6.tar.gz",`: false,
		`"download_url" : "https://example.org/authors/id/L/LE/LEONT/perl-5.44.0.tar.gz",`:       false,
	} {
		if perlDownload.MatchString(answer) != matches {
			t.Errorf("perlDownload.MatchString(%q) != %v", answer, matches)
		}
	}
}

func TestTaggedCommit(t *testing.T) {
	const object = "0123456789012345678901234567890123456789"
	text := "object " + object + "\ntype commit\ntag v1.9.4\ntagger A <a@b> 1 +0000\n\nrelease\n"
	if commit, ok := taggedCommit(text, "v1.9.4"); !ok || commit != object {
		t.Errorf("taggedCommit = %q, %v", commit, ok)
	}
	// A signed tag of an older release, served under a newer name, holds its own name.
	if _, ok := taggedCommit(text, "v1.9.5"); ok {
		t.Error("a tag of another name passed")
	}
}
