package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestCheckListedBindsTheName(t *testing.T) {
	file := filepath.Join(t.TempDir(), "policy-2.tar.bz2")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	const empty = "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"
	for list, fails := range map[string]bool{
		empty + "  policy-2.tar.bz2\n": false,
		empty + "  policy-1.tar.bz2\n": true,
		"00  policy-2.tar.bz2\n":       true,
	} {
		if err := checkListed(list, file); (err != nil) != fails {
			t.Errorf("%q: %v", list, err)
		}
	}
}

func TestCheckInitLabel(t *testing.T) {
	for contexts, fails := range map[string]bool{
		"/usr/libexec/confined/init\t--\tsystem_u:object_r:init_exec_t:s0\n": false,
		"/usr/libexec(/.*)?\tsystem_u:object_r:bin_t:s0\n":                   true,
	} {
		if err := checkInitLabel(contexts); (err != nil) != fails {
			t.Errorf("%q: %v", contexts, err)
		}
	}
}
