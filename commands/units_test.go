package commands

import (
	"reflect"
	"testing"
)

func testUnitTree() UnitTree {
	return UnitTree{
		Files: map[string]string{
			"graphical.target":    "[Unit]\nRequires=multi-user.target\n",
			"multi-user.target":   "[Unit]\nWants=basic.target\n",
			"basic.target":        "",
			"a.service":           "[Unit]\nRequires=b.service\nWants=c.service\nOnFailure=fail.target\n[Install]\nAlso=a-extra.service\n",
			"b.service":           "[Unit]\nRequires=masked.service\n",
			"c.service":           "[Unit]\nRequires=basic.target\n",
			"d.socket":            "[Socket]\nListenStream=1\n",
			"d.service":           "",
			"e.timer":             "[Timer]\nUnit=f.service\n",
			"f.service":           "",
			"fail.target":         "",
			"bus.service":         "",
			"getty@.service":      "[Unit]\nWants=tpm.service\n",
			"a-extra.service":     "",
			"unlisted.service":    "",
			"masked.service":      "",
			"tpm.service":         "",
			"repo.service":        "",
			"preset-only.service": "",
		},
		DropIns: map[string][]string{"c.service": {"[Unit]\nWants=\nWants=g.service\n"}, "getty@.service": {"[Unit]\nWants=extra.service\n"}},
		Aliases: map[string]string{"default.target": "graphical.target", "dbus.service": "bus.service"},
		Links: map[string][]string{
			"multi-user.target.wants": {"a.service", "d.socket", "e.timer", "getty@tty1.service"},
		},
		Masked:       map[string]bool{"masked.service": true},
		Default:      "default.target",
		BusStarted:   []string{"dbus.service", "masked.service", "d.service", "ghost.service"},
		DeviceWanted: []string{"unlisted.service"},
	}
}

func TestUnitReachability(t *testing.T) {
	tree := testUnitTree()
	reached := tree.reachable([]string{"default.target"})
	for _, want := range []string{"graphical.target", "multi-user.target", "a.service", "b.service", "c.service", "d.socket", "d.service", "e.timer", "f.service", "getty@tty1.service", "tpm.service", "extra.service", "g.service"} {
		if _, found := reached[want]; !found {
			t.Errorf("%s stayed unreached", want)
		}
	}
	if _, found := reached["a-extra.service"]; found {
		t.Error("an Also= entry counted as a dependency")
	}
	if _, found := reached["fail.target"]; found {
		t.Error("an OnFailure= entry counted as a dependency")
	}
	if got := reached["g.service"]; got != "c.service" {
		t.Errorf("g.service was reached from %q, want c.service", got)
	}
}

func TestUnitTreeProblems(t *testing.T) {
	tree := testUnitTree()
	tree.Enabled = []string{"a.service", "repo.service", "dbus.service", "stray.service"}
	preset := "# a comment\nenable a.service\nenable preset-only.service\nenable missing.service\nenable bus.service\ndisable *\n"
	got := UnitTreeProblems(tree, preset, []string{"repo.service"})
	want := []string{
		"b.service requires masked.service, which is masked.",
		"The preset names missing.service, which the tree omits.",
		"stray.service is enabled without a name in the preset or the repository's units.",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("UnitTreeProblems = %q, want %q", got, want)
	}
	tree.Enabled = []string{"a-extra.service"}
	if got := UnitTreeProblems(tree, "enable a.service\n", nil); len(got) != 1 || got[0] != "b.service requires masked.service, which is masked." {
		t.Errorf("a unit that Also= adds counted as stray: %q", got)
	}
}

func TestDynamicActivations(t *testing.T) {
	got := DynamicActivations(testUnitTree())
	want := []string{
		"A D-Bus request starts bus.service.",
		"A device starts unlisted.service.",
		"OnFailure of a.service starts fail.target.",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("DynamicActivations = %q, want %q", got, want)
	}
}

func TestTemplateName(t *testing.T) {
	for name, want := range map[string]string{"getty@tty1.service": "getty@.service", "getty@.service": "getty@.service", "a.service": "a.service", "a@b.c.service": "a@.service"} {
		if got := templateName(name); got != want {
			t.Errorf("templateName(%q) = %q, want %q", name, got, want)
		}
	}
}
