package main

import (
	"slices"
	"strings"
	"testing"
)

// installFakeFiles replaces readFile and listDirectory with fakes over a set of files, and records the logged lines.
func installFakeFiles(t *testing.T) (map[string]string, *[]string) {
	t.Helper()
	files, logs := map[string]string{}, &[]string{}
	savedRead, savedList, savedLog := readFile, listDirectory, logLine
	t.Cleanup(func() { readFile, listDirectory, logLine = savedRead, savedList, savedLog })
	readFile = func(path string) (string, bool) { content, found := files[path]; return content, found }
	listDirectory = func(directory string) ([]string, bool) {
		var names []string
		for path := range files {
			if name, found := strings.CutPrefix(path, directory+"/"); found && !strings.Contains(name, "/") {
				names = append(names, name)
			}
		}
		slices.Sort(names)
		return names, true
	}
	logLine = func(text string) { *logs = append(*logs, text) }
	return files, logs
}

func TestLoadModules(t *testing.T) {
	files, logs := installFakeFiles(t)
	var loaded []string
	saved := loadModule
	t.Cleanup(func() { loadModule = saved })
	loadModule = func(path string) bool { loaded = append(loaded, path); return true }
	files["/proc/sys/kernel/osrelease"] = "7\n"
	files["/usr/lib/modules/7/modules.dep"] = "k/dm-crypt.ko.xz: k/dm-mod.ko.xz\nk/dm-mod.ko.xz:\nk/vfat.ko.xz: k/fat.ko.xz\nk/fat.ko.xz:\nk/unused.ko.xz:\n"
	files["/usr/lib/modules/7/modules.builtin"] = "k/ext4.ko\n"
	files["/load/b.conf"] = "# comment\n\nvfat\n"
	files["/load/a.conf"] = "dm_crypt\next4\ndm_mod"
	files["/load/c.txt"] = "unused\n"
	want := []string{"/usr/lib/modules/7/k/dm-mod.ko.xz", "/usr/lib/modules/7/k/dm-crypt.ko.xz", "/usr/lib/modules/7/k/fat.ko.xz", "/usr/lib/modules/7/k/vfat.ko.xz"}
	if !loadModules("/load") || !slices.Equal(loaded, want) {
		t.Errorf("loaded %q, logs %v", loaded, *logs)
	}
	for name, list := range map[string]string{"only a comment": "# only a comment\n", "a missing module": "missing\n"} {
		files, logs = installFakeFiles(t)
		loaded = nil
		files["/proc/sys/kernel/osrelease"] = "7\n"
		files["/usr/lib/modules/7/modules.dep"] = "k/dm-mod.ko.xz:\n"
		files["/usr/lib/modules/7/modules.builtin"] = ""
		files["/load/a.conf"] = list
		if loadModules("/load") || len(loaded) != 0 {
			t.Errorf("%s: loaded %q", name, loaded)
		}
	}
}
