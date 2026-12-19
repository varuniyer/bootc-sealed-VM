package commands

import (
	"slices"
	"sort"
	"strings"
)

// UnitTree is the part of a systemd unit tree that decides which units start. Its maps hold texts
// and links by the name of the unit file or directory that carries them, and Enabled, BusStarted,
// and DeviceWanted list the units that /etc links, D-Bus service files name, and udev rules add.
type UnitTree struct {
	Files        map[string]string
	DropIns      map[string][]string
	Aliases      map[string]string
	Links        map[string][]string
	Enabled      []string
	Masked       map[string]bool
	Default      string
	BusStarted   []string
	DeviceWanted []string
}

// unitValues returns the values of key in section across texts, in order. An assignment with an
// empty value empties the list, as systemd does.
func unitValues(texts []string, section string, key string) []string {
	var values []string
	for _, text := range texts {
		current := ""
		for _, line := range strings.Split(text, "\n") {
			line = strings.TrimSpace(line)
			if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
				current = line[1 : len(line)-1]
				continue
			}
			name, value, found := strings.Cut(line, "=")
			if !found || current != section || strings.TrimSpace(name) != key {
				continue
			}
			if strings.TrimSpace(value) == "" {
				values = nil
			} else {
				values = append(values, strings.Fields(value)...)
			}
		}
	}
	return values
}

// templateName returns the template of an instance, like getty@.service for getty@tty1.service,
// and the name itself when it is a plain unit.
func templateName(name string) string {
	at, dot := strings.Index(name, "@"), strings.LastIndex(name, ".")
	if at < 0 || dot < at+2 {
		return name
	}
	return name[:at+1] + name[dot:]
}

// canonical returns the unit that name names, through its aliases.
func (tree UnitTree) canonical(name string) string {
	for range 8 {
		target, found := tree.Aliases[name]
		if !found {
			break
		}
		name = target
	}
	return name
}

// texts returns the unit file of name, or of its template, followed by the drop-ins of both.
func (tree UnitTree) texts(name string) []string {
	var texts []string
	if text, found := tree.Files[name]; found {
		texts = append(texts, text)
	} else if text, found := tree.Files[templateName(name)]; found {
		texts = append(texts, text)
	}
	if template := templateName(name); template != name {
		texts = append(texts, tree.DropIns[template]...)
	}
	return append(texts, tree.DropIns[name]...)
}

// dependencies returns the units that name starts when it starts, the ones it requires apart from
// the ones it only wants. A socket, a timer, and a path start the unit they trigger.
func (tree UnitTree) dependencies(name string) (required []string, wanted []string) {
	texts := tree.texts(name)
	for _, key := range []string{"Requires", "Requisite", "BindsTo"} {
		required = append(required, unitValues(texts, "Unit", key)...)
	}
	required = append(required, tree.Links[name+".requires"]...)
	wanted = append(wanted, unitValues(texts, "Unit", "Wants")...)
	wanted = append(wanted, unitValues(texts, "Unit", "Upholds")...)
	wanted = append(wanted, tree.Links[name+".wants"]...)
	dot := strings.LastIndex(name, ".")
	if dot < 0 {
		return required, wanted
	}
	section, key := "", ""
	switch name[dot:] {
	case ".socket":
		section, key = "Socket", "Service"
	case ".timer":
		section, key = "Timer", "Unit"
	case ".path":
		section, key = "Path", "Unit"
	default:
		return required, wanted
	}
	triggered := unitValues(texts, section, key)
	if len(triggered) == 0 {
		triggered = []string{name[:dot] + ".service"}
	}
	return required, append(wanted, triggered...)
}

// reachable returns each unit that the roots start through dependencies, with the unit that
// first reached it.
func (tree UnitTree) reachable(roots []string) map[string]string {
	reached := map[string]string{}
	queue := []string{}
	for _, root := range roots {
		root = tree.canonical(root)
		reached[root] = ""
		queue = append(queue, root)
	}
	for len(queue) > 0 {
		name := queue[0]
		queue = queue[1:]
		required, wanted := tree.dependencies(name)
		for _, next := range append(required, wanted...) {
			next = tree.canonical(next)
			if _, seen := reached[next]; !seen {
				reached[next] = name
				queue = append(queue, next)
			}
		}
	}
	return reached
}

// reachedFromDefault returns the units that default.target starts, with the unit that first reached
// each, and their names in order.
func (tree UnitTree) reachedFromDefault() (map[string]string, []string) {
	reached := tree.reachable([]string{tree.Default})
	names := make([]string, 0, len(reached))
	for name := range reached {
		names = append(names, name)
	}
	sort.Strings(names)
	return reached, names
}

// hasUnitFile reports whether a unit file or a template of the unit that name names exists.
func (tree UnitTree) hasUnitFile(name string) bool {
	name = tree.canonical(name)
	_, isFile := tree.Files[name]
	_, isTemplate := tree.Files[templateName(name)]
	return isFile || isTemplate
}

func (tree UnitTree) masked(name string) bool {
	return tree.Masked[name] || tree.Masked[tree.canonical(name)]
}

// UnitTreeProblems returns a line for each fault in the tree: a unit that the default target
// reaches and that requires a masked unit, a unit that the preset names and the tree omits, and an
// enabled unit that the preset and repositoryUnits leave unnamed.
func UnitTreeProblems(tree UnitTree, preset string, repositoryUnits []string) []string {
	var problems []string
	_, names := tree.reachedFromDefault()
	for _, name := range names {
		required, _ := tree.dependencies(name)
		for _, need := range required {
			if tree.masked(need) {
				problems = append(problems, name+" requires "+need+", which is masked.")
			}
		}
	}
	allowed := map[string]bool{}
	var presetUnits []string
	for _, line := range strings.Split(preset, "\n") {
		verb, name, found := strings.Cut(strings.TrimSpace(line), " ")
		if found && verb == "enable" && !strings.Contains(name, "*") {
			presetUnits = append(presetUnits, strings.TrimSpace(name))
		}
	}
	// A unit's [Install] section adds the units that it names through Also=.
	for _, name := range presetUnits[:len(presetUnits):len(presetUnits)] {
		presetUnits = append(presetUnits, unitValues(tree.texts(name), "Install", "Also")...)
	}
	for _, name := range presetUnits {
		allowed[tree.canonical(name)] = true
		if !tree.hasUnitFile(name) {
			problems = append(problems, "The preset names "+name+", which the tree omits.")
		}
	}
	for _, name := range repositoryUnits {
		allowed[tree.canonical(name)] = true
	}
	enabled := append([]string(nil), tree.Enabled...)
	sort.Strings(enabled)
	for _, name := range enabled {
		if !allowed[tree.canonical(name)] && !allowed[templateName(tree.canonical(name))] {
			problems = append(problems, name+" is enabled without a name in the preset or the repository's units.")
		}
	}
	return problems
}

// DynamicActivations returns a line for each unit that the default target's dependencies leave out
// and that a D-Bus request, a device, or the failure or success of a reached unit starts.
// Only a name that a unit file or alias answers starts a unit.
func DynamicActivations(tree UnitTree) []string {
	reached, names := tree.reachedFromDefault()
	var lines []string
	add := func(how string, name string) {
		name = tree.canonical(name)
		if _, boot := reached[name]; !boot && !tree.masked(name) && tree.hasUnitFile(name) {
			lines = append(lines, how+" starts "+name+".")
		}
	}
	for _, name := range tree.BusStarted {
		add("A D-Bus request", name)
	}
	for _, name := range tree.DeviceWanted {
		add("A device", name)
	}
	for _, name := range names {
		for _, key := range []string{"OnFailure", "OnSuccess"} {
			for _, target := range unitValues(tree.texts(name), "Unit", key) {
				add(key+" of "+name, target)
			}
		}
	}
	sort.Strings(lines)
	return slices.Compact(lines)
}
