package main

import (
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
