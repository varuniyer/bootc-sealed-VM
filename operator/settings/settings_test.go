package settings

import (
	"encoding/json"
	"os"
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
	var values map[string]any
	if err := json.Unmarshal(content, &values); err != nil {
		t.Fatal(err)
	}
	if settings.Domain != values["DOMAIN"] || settings.Repository != values["REPOSITORY"] || len(settings.WebsiteAliasDomains) != len(values["WEBSITE_ALIAS_DOMAINS"].([]any)) {
		t.Errorf("Load gave %+v for %v", settings, values)
	}
}
