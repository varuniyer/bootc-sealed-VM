package commands_test

import (
	"testing"

	"commands/formatting"
)

func TestEveryFileIsFormatted(t *testing.T) {
	unformatted, err := formatting.Unformatted(".")
	if err != nil || len(unformatted) > 0 {
		t.Errorf("gofmt would change %v (%v)", unformatted, err)
	}
}
