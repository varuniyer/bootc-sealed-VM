package settings

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestReadsRepositorySettings(t *testing.T) {
	settings, failure := Load("../../settings.json")
	if failure != "" {
		t.Fatal(failure)
	}
	content, err := os.ReadFile("../../settings.json")
	if err != nil {
		t.Fatal(err)
	}
	var values struct {
		Domain              string   `json:"DOMAIN"`
		Repository          string   `json:"REPOSITORY"`
		GitHubRepository    string   `json:"GITHUB_REPOSITORY"`
		WebsiteAliasDomains []string `json:"WEBSITE_ALIAS_DOMAINS"`
	}
	if err := json.Unmarshal(content, &values); err != nil {
		t.Fatal(err)
	}
	if settings.Domain != values.Domain || settings.Repository != values.Repository || settings.GitHubRepository != values.GitHubRepository || !slices.Equal(settings.WebsiteAliasDomains, values.WebsiteAliasDomains) {
		t.Errorf("Load gave %+v for %v", settings, values)
	}
}

func TestLoadRefusesInvalidSettings(t *testing.T) {
	content, err := os.ReadFile("../../settings.json")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, key, want string
		value           any
		remove          bool
	}{
		{"unknown key", "UNKNOWN_SETTING", "is an unknown setting", "x", false},
		{"missing string", "DOMAIN", "missing or empty", nil, true},
		{"empty string", "ACME_EMAIL", "missing or empty", "", false},
		{"zero count", "VM_BOOT_VOLUME_SIZE", "below 1", 0, false},
		{"missing list", "MAIL_ALIAS_DOMAINS", "is missing", nil, true},
		{"empty list item", "MAIL_ALIAS_DOMAINS", "holds an empty item", []string{""}, false},
		{"repeated list item", "MAIL_ALIAS_DOMAINS", "twice", []string{"x.example.org", "x.example.org"}, false},
		{"empty website alias domains", "WEBSITE_ALIAS_DOMAINS", "redirect site takes at least one domain", []string{}, false},
		{"invalid MTA-STS mode", "MTA_STS_MODE", "RFC 8461", "invalid", false},
		{"MTA-STS max age over RFC 8461's", "MTA_STS_MAX_AGE", "RFC 8461", 31557601, false},
		{"build path under VM path", "BUILD_PARAMETER_PATH", "BUILD_PARAMETER_PATH and VM_PARAMETER_PATH", "/sealed-go-linux-vm/build/", false},
		{"VM path under build path", "VM_PARAMETER_PATH", "BUILD_PARAMETER_PATH and VM_PARAMETER_PATH", "/sealed-go-linux-build/vm/", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var values map[string]any
			if err := json.Unmarshal(content, &values); err != nil {
				t.Fatal(err)
			}
			if tc.remove {
				delete(values, tc.key)
			} else {
				values[tc.key] = tc.value
			}
			changed, err := json.Marshal(values)
			if err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(t.TempDir(), "settings.json")
			if err := os.WriteFile(path, changed, 0600); err != nil {
				t.Fatal(err)
			}
			if _, failure := Load(path); !strings.Contains(failure, tc.key) || !strings.Contains(failure, tc.want) {
				t.Errorf("Load returned %q, want %s and %s", failure, tc.key, tc.want)
			}
		})
	}
}
