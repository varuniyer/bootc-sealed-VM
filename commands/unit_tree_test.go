package commands

import (
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
)

var unitSuffix = regexp.MustCompile(`\.(service|socket|timer|path|target|mount|automount|swap|device|slice|scope)$`)

// readDirectory returns the entries of path, or none when it is missing.
func readDirectory(t *testing.T, path string) []os.DirEntry {
	t.Helper()
	entries, err := os.ReadDir(path)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	return entries
}

func readText(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// readUnitTree reads the unit files, links, masks, D-Bus service files, and udev rules of the tree
// under root.
func readUnitTree(t *testing.T, root string) UnitTree {
	t.Helper()
	tree := UnitTree{Files: map[string]string{}, DropIns: map[string][]string{}, Aliases: map[string]string{}, Links: map[string][]string{}, Masked: map[string]bool{}, Default: "default.target"}
	dropIns := map[string]map[string]string{}
	for _, directory := range []string{"usr/lib/systemd/system", "etc/systemd/system"} {
		for _, entry := range readDirectory(t, filepath.Join(root, directory)) {
			name, path := entry.Name(), filepath.Join(root, directory, entry.Name())
			switch {
			case entry.Type()&os.ModeSymlink != 0:
				target, err := os.Readlink(path)
				if err != nil {
					t.Fatal(err)
				}
				if target == "/dev/null" {
					tree.Masked[name] = true
				} else if unitSuffix.MatchString(name) && unitSuffix.MatchString(target) {
					tree.Aliases[name] = filepath.Base(target)
				}
			case entry.IsDir() && (strings.HasSuffix(name, ".wants") || strings.HasSuffix(name, ".requires")):
				for _, link := range readDirectory(t, path) {
					tree.Links[name] = append(tree.Links[name], link.Name())
					if strings.HasPrefix(directory, "etc") {
						tree.Enabled = append(tree.Enabled, link.Name())
					}
				}
			case entry.IsDir() && strings.HasSuffix(name, ".d"):
				unit := strings.TrimSuffix(name, ".d")
				for _, file := range readDirectory(t, path) {
					if strings.HasSuffix(file.Name(), ".conf") {
						if dropIns[unit] == nil {
							dropIns[unit] = map[string]string{}
						}
						dropIns[unit][file.Name()] = readText(t, filepath.Join(path, file.Name()))
					}
				}
			case unitSuffix.MatchString(name):
				tree.Files[name] = readText(t, path)
			}
		}
	}
	for unit, files := range dropIns {
		var names []string
		for name := range files {
			names = append(names, name)
		}
		sort.Strings(names)
		for _, name := range names {
			tree.DropIns[unit] = append(tree.DropIns[unit], files[name])
		}
	}
	for _, entry := range readDirectory(t, filepath.Join(root, "usr/share/dbus-1/system-services")) {
		if unit := unitValues([]string{readText(t, filepath.Join(root, "usr/share/dbus-1/system-services", entry.Name()))}, "D-BUS Service", "SystemdService"); len(unit) == 1 {
			tree.BusStarted = append(tree.BusStarted, unit[0])
		}
	}
	for _, directory := range []string{"usr/lib/udev/rules.d", "etc/udev/rules.d"} {
		for _, entry := range readDirectory(t, filepath.Join(root, directory)) {
			for _, match := range regexp.MustCompile(`SYSTEMD_WANTS\}\+?="([^"]*)"`).FindAllStringSubmatch(readText(t, filepath.Join(root, directory, entry.Name())), -1) {
				tree.DeviceWanted = append(tree.DeviceWanted, strings.Fields(match[1])...)
			}
		}
	}
	if _, found := tree.Files[tree.canonical(tree.Default)]; !found {
		t.Fatal("default.target names a missing unit file.")
	}
	return tree
}

// TestComposedTree checks the finished image's tree, which the unit-reachability stage names in
// UNIT_ROOT, and lists the units that something other than a dependency starts.
func TestComposedTree(t *testing.T) {
	root, set := os.LookupEnv("UNIT_ROOT")
	if !set {
		t.Skip("The unit-reachability stage sets UNIT_ROOT to the finished image's tree.")
	}
	var repositoryUnits []string
	for _, entry := range readDirectory(t, os.Getenv("REPOSITORY_UNITS")) {
		repositoryUnits = append(repositoryUnits, entry.Name())
	}
	if len(repositoryUnits) == 0 {
		t.Fatal("REPOSITORY_UNITS names an empty or missing directory of the repository's unit files.")
	}
	tree := readUnitTree(t, root)
	for _, problem := range UnitTreeProblems(tree, readText(t, filepath.Join(root, "usr/lib/systemd/system-preset/00-bootc-sealed-vm.preset")), repositoryUnits) {
		t.Error(problem)
	}
	for _, line := range DynamicActivations(tree) {
		t.Log(line)
	}
}

// TestReadUnitTree reads a small tree and checks each kind of file that readUnitTree takes from it.
func TestReadUnitTree(t *testing.T) {
	root := t.TempDir()
	files := map[string]string{
		"usr/lib/systemd/system/default.target":                "[Unit]\nWants=a.service\n",
		"usr/lib/systemd/system/a.service":                     "[Service]\nExecStart=/bin/a\n",
		"usr/lib/systemd/system/a.service.d/10-first.conf":     "[Unit]\nWants=b.service\n",
		"usr/lib/systemd/system/b.service":                     "[Service]\nExecStart=/bin/b\n",
		"etc/systemd/system/multi-user.target.wants/b.service": "",
		"usr/share/dbus-1/system-services/x.service":           "[D-BUS Service]\nSystemdService=x.service\n",
		"usr/lib/udev/rules.d/90-x.rules":                      "SUBSYSTEM==\"net\", TAG+=\"systemd\", ENV{SYSTEMD_WANTS}+=\"y.service z.service\"\n",
	}
	for name, text := range files {
		path := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for link, target := range map[string]string{"etc/systemd/system/masked.service": "/dev/null", "etc/systemd/system/alias.service": "a.service"} {
		if err := os.Symlink(target, filepath.Join(root, link)); err != nil {
			t.Fatal(err)
		}
	}
	tree := readUnitTree(t, root)
	if len(tree.Files) != 3 || tree.Aliases["alias.service"] != "a.service" || !tree.Masked["masked.service"] {
		t.Errorf("unit files, aliases, or masks differ: %+v", tree)
	}
	if got := tree.DropIns["a.service"]; len(got) != 1 || !strings.Contains(got[0], "b.service") {
		t.Errorf("drop-ins = %q", got)
	}
	if got := tree.Enabled; len(got) != 1 || got[0] != "b.service" {
		t.Errorf("enabled = %q", got)
	}
	if got := strings.Join(tree.BusStarted, " ") + "|" + strings.Join(tree.DeviceWanted, " "); got != "x.service|y.service z.service" {
		t.Errorf("D-Bus and device starts = %q", got)
	}
}
