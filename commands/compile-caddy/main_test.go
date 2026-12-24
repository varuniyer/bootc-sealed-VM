package main

import (
	"os"
	"slices"
	"testing"
)

func TestAcceptedGoVersions(t *testing.T) {
	const day = 24 * 60 * 60
	tags := "1000000 go1.27.0\n2000000 go1.27.1\n9000000 go1.27.2\n"
	for name, test := range map[string]struct {
		tagTime int64
		want    []string
	}{
		"a day after the newest":   {2000000 + day, []string{"go1.27.1"}},
		"within a day of a newest": {2000000 + day - 1, []string{"go1.27.1", "go1.27.0"}},
		"at a release":             {9000000, []string{"go1.27.2", "go1.27.1"}},
		"before every release":     {999999, []string{}},
	} {
		if got := acceptedGoVersions(tags, test.tagTime); !slices.Equal(got, test.want) {
			t.Errorf("%s: %q, want %q", name, got, test.want)
		}
	}
}

func TestCheckModuleSums(t *testing.T) {
	t.Chdir(t.TempDir())
	for name, test := range map[string]struct {
		compileSums string
		fails       bool
	}{
		"pinned and Caddy's own": {"a v1 h1:x\n" + caddyModule + " v2.0.0/go.mod h1:y\n", false},
		"an unpinned module":     {"a v1 h1:x\nb v1 h1:z\n", true},
		"another hash":           {"a v1 h1:y\n", true},
		"another Caddy":          {caddyModule + " v2.0.1 h1:y\n", true},
	} {
		if err := os.WriteFile("tag.sum", []byte("a v1 h1:x\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile("compile.sum", []byte(test.compileSums), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := checkModuleSums("tag.sum", "compile.sum", "v2.0.0"); (err != nil) != test.fails {
			t.Errorf("%s: %v", name, err)
		}
	}
}
