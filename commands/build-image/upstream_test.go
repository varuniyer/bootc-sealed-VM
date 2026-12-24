package main

import (
	"testing"

	"commands"
)

func TestNewestLLVM(t *testing.T) {
	listing := `<a href="llvm-9.0.1-aarch64.tar.xz">x</a><a href="llvm-23.1.10-aarch64.tar.xz">x</a><a href="llvm-23.1.9-aarch64.tar.xz">x</a>` +
		`<a href="llvm-24.0.0-rc1-aarch64.tar.xz">x</a><a href="llvm-30.0.0-x86_64.tar.xz">x</a>`
	if got, ok := newestLLVM(listing); got != "23.1.10" || !ok {
		t.Errorf("newestLLVM = %q, %v", got, ok)
	}
	if _, ok := newestLLVM("none"); ok {
		t.Error("newestLLVM found a release in nothing")
	}
}

func TestReleaseVersion(t *testing.T) {
	for tag, want := range map[string]string{"v3.12.1": "3.12.1", "RELEASE_2_20260922": "2.20260922"} {
		if got, ok := releaseVersion(`{"tag_name":"` + tag + `"}`); got != want || !ok {
			t.Errorf("%s: %q, %v", tag, got, ok)
		}
	}
}

func TestNewestKernel(t *testing.T) {
	if got, ok := commands.NewestKernel(`{"latest_stable":{"version":"7.3.11"},"releases":[{"version":"7.4"}]}`); got != "7.3.11" || !ok {
		t.Errorf("NewestKernel = %q, %v", got, ok)
	}
}
