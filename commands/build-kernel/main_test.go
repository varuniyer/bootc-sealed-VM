package main

import (
	"os"
	"path/filepath"
	"testing"
)

func writeFile(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestCheckFragment(t *testing.T) {
	configuration := writeFile(t, "CONFIG_CFI=y\n# CONFIG_RUST is not set\nCONFIG_KEY=\"\"\n")
	if err := checkFragment(configuration, writeFile(t, "# A comment.\nCONFIG_CFI=y\n# CONFIG_RUST is not set\n# CONFIG_ABSENT is not set\nCONFIG_KEY=\"\"\n")); err != nil {
		t.Error(err)
	}
	for _, fragment := range []string{"CONFIG_MODULE_SIG=y\n", "CONFIG_CFI=m\n", "# CONFIG_CFI is not set\n"} {
		if err := checkFragment(configuration, writeFile(t, fragment)); err == nil {
			t.Errorf("checkFragment accepted %q", fragment)
		}
	}
}

func TestCheckVersion(t *testing.T) {
	makefile := func(sublevel, extra string) string {
		return "# SPDX\nVERSION = 7\nPATCHLEVEL = 3\nSUBLEVEL = " + sublevel + "\nEXTRAVERSION =" + extra + "\nNAME = x\n"
	}
	for _, test := range []struct {
		makefile, release string
		fails             bool
	}{
		{makefile("11", ""), "7.3.11", false},
		{makefile("0", ""), "7.3", false},
		{makefile("10", ""), "7.3.11", true},
		{makefile("11", " -rc1"), "7.3.11", true},
	} {
		if err := checkVersion(test.makefile, releasePattern.FindStringSubmatch(test.release)); (err != nil) != test.fails {
			t.Errorf("%s: %v", test.release, err)
		}
	}
}
