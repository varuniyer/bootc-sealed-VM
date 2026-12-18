package settings

import (
	"encoding/json"
	"os"
	"slices"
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
		WebsiteAliasDomains []string `json:"WEBSITE_ALIAS_DOMAINS"`
	}
	if err := json.Unmarshal(content, &values); err != nil {
		t.Fatal(err)
	}
	if settings.Domain != values.Domain || settings.Repository != values.Repository || !slices.Equal(settings.WebsiteAliasDomains, values.WebsiteAliasDomains) {
		t.Errorf("Load gave %+v for %v", settings, values)
	}
}
