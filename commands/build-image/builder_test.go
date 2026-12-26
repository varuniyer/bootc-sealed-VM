package main

import (
	"slices"
	"strings"
	"testing"
)

func TestMountBuilderStopsOnAFetchThatFails(t *testing.T) {
	m := installFakeMachine(t)
	m.fails = "signed-go-build fetch"
	if err := testBuild().mountBuilder(); err == nil {
		t.Fatal("the build mounted a builder that fetch refused")
	}
	if slices.ContainsFunc(m.lines, func(line string) bool { return strings.HasPrefix(line, "mount ") }) {
		t.Errorf("ran %q", m.lines)
	}
}
