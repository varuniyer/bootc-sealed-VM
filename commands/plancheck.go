package commands

import (
	"io"
	"regexp"
	"slices"
	"strings"
)

// Stored is one item that Stalwart's snapshot holds: its object type, and the index in the
// snapshot where its value starts.
type Stored struct {
	Object string
	Start  int
}

// valueStarts returns the index where each value of s starts, a sequence of JSON values with optional
// space between them.
func valueStarts(s string) ([]int, bool) {
	var starts []int
	decoder := newDecoder(s, 0)
	for {
		value, err := decoder.ReadValue()
		if err == io.EOF {
			return starts, true
		}
		if err != nil {
			return starts, false
		}
		starts = append(starts, int(decoder.InputOffset())-len(value))
	}
}

// PlannedObjects returns the object type of each operation of plan, one JSON object after another,
// that is no create, each on a line of its own.
func PlannedObjects(plan string) (string, bool) {
	starts, ok := valueStarts(plan)
	if !ok {
		return "", false
	}
	var out strings.Builder
	for _, start := range starts {
		operation, ok := memberText(plan, start, "@type")
		if !ok {
			return "", false
		}
		object, ok := memberText(plan, start, "object")
		if !ok {
			return "", false
		}
		if operation != "create" {
			out.WriteString(object + "\n")
		}
	}
	return out.String(), true
}

// sameValue reports whether the value at a[i] equals the value at b[k], as values and not as
// texts: two numbers are equal when appendNumber writes them the same, and two objects when they
// have the same keys and each key's last values are equal.
func sameValue(a string, i int, b string, k int, depth int) bool {
	if depth == 0 {
		return false
	}
	if byteAt(a, i) == '[' {
		aItems, ok1 := ItemStarts(a, i)
		bItems, ok2 := ItemStarts(b, k)
		if !ok1 || !ok2 || len(aItems) != len(bItems) {
			return false
		}
		for n := range aItems {
			if !sameValue(a, aItems[n], b, bItems[n], depth-1) {
				return false
			}
		}
		return true
	}
	if byteAt(a, i) == '{' {
		aEntries, ok1 := ReadEntries(a, i)
		bEntries, ok2 := ReadEntries(b, k)
		if !ok1 || !ok2 {
			return false
		}
		for _, entry := range bEntries {
			if _, found := EntryStart(aEntries, entry.Key); !found {
				return false
			}
		}
		for _, entry := range aEntries {
			aStart, _ := EntryStart(aEntries, entry.Key)
			bStart, found := EntryStart(bEntries, entry.Key)
			if !found || !sameValue(a, aStart, b, bStart, depth-1) {
				return false
			}
		}
		return true
	}
	aValue, ok1 := ReadScalar(a, i)
	bValue, ok2 := ReadScalar(b, k)
	if !ok1 || !ok2 || aValue.Kind != bValue.Kind {
		return false
	}
	if aValue.Kind == '0' {
		return string(appendNumber(nil, aValue.Text)) == string(appendNumber(nil, bValue.Text))
	}
	return aValue.Text == bValue.Text
}

// SameDocument reports whether a and b each hold one JSON value whole and the two values are equal
// as sameValue compares them. A text that holds no such value equals nothing.
func SameDocument(a string, b string) bool {
	aStart, ok1 := DocumentStart(a)
	bStart, ok2 := DocumentStart(b)
	return ok1 && ok2 && sameValue(a, aStart, b, bStart, maxDepth)
}

func compact(s string, i int) string {
	out, _ := appendCompact(nil, s, i)
	return string(out)
}

// indexKey is decimal digits, the key of an item of a list that Stalwart numbers.
var indexKey = regexp.MustCompile(`\A[0-9]+\z`)

// differences returns a line for each value that the planned value at plan[planStart] sets and the
// stored value at snapshot[snapshotStart] lacks or holds with another value, with path naming the
// value. A "#" reference names an object by its plan id, which the snapshot replaces with its own.
func differences(plan string, planStart int, snapshot string, snapshotStart int, path string, depth int) []string {
	if depth == 0 {
		return []string{path + ": nested too deep"}
	}
	if byteAt(plan, planStart) == '"' {
		text, _ := StringAt(plan, planStart)
		if strings.HasPrefix(text, "#") {
			return nil
		}
	}
	if byteAt(plan, planStart) != '{' {
		// Stalwart masks a password hash even under --include-secrets.
		masked, isString := StringAt(snapshot, snapshotStart)
		if sameValue(plan, planStart, snapshot, snapshotStart, maxDepth) || (byteAt(plan, planStart) == '"' && isString && masked == "****") {
			return nil
		}
		return []string{path + ": plan " + compact(plan, planStart) + ", stored " + compact(snapshot, snapshotStart)}
	}
	if byteAt(snapshot, snapshotStart) != '{' {
		return []string{path + ": stored " + compact(snapshot, snapshotStart)}
	}
	plannedItems, _ := ReadEntries(plan, planStart)
	stored, _ := ReadEntries(snapshot, snapshotStart)
	// An empty object clears a stored list, so it matches only an empty stored object.
	if len(plannedItems) == 0 {
		if len(stored) == 0 {
			return nil
		}
		return []string{path + ": plan {}, stored " + compact(snapshot, snapshotStart)}
	}
	numbered := !slices.ContainsFunc(plannedItems, func(item Entry) bool { return !indexKey.MatchString(item.Key) })
	var lines []string
	for _, item := range plannedItems {
		// Stalwart numbers a list's items again, so each planned item may match any stored item.
		if numbered {
			if !slices.ContainsFunc(stored, func(candidate Entry) bool {
				return len(differences(plan, item.Start, snapshot, candidate.Start, "", depth-1)) == 0
			}) {
				lines = append(lines, path+"."+item.Key+": no stored item matches")
			}
			continue
		}
		start, found := EntryStart(stored, item.Key)
		if found {
			lines = append(lines, differences(plan, item.Start, snapshot, start, path+"."+item.Key, depth-1)...)
		} else {
			lines = append(lines, path+"."+item.Key+": not stored")
		}
	}
	return lines
}

// matchesOn reports whether the planned item at plan[planStart] and the stored item at
// snapshot[snapshotStart] give each key of matchOn equal values.
func matchesOn(plan string, planStart int, snapshot string, snapshotStart int, matchOn []string) bool {
	for _, key := range matchOn {
		// A missing member counts as null.
		plannedStart, planFound := memberValue(plan, planStart, key)
		storedStart, storedFound := memberValue(snapshot, snapshotStart, key)
		same := true
		switch {
		case planFound && storedFound:
			same = sameValue(plan, plannedStart, snapshot, storedStart, maxDepth)
		case planFound:
			same = byteAt(plan, plannedStart) == 'n'
		case storedFound:
			same = byteAt(snapshot, storedStart) == 'n'
		}
		if !same {
			return false
		}
	}
	return true
}

// PlanDifferences returns a line for each value that plan, the operations that check-plan.sh
// applied, sets and snapshot, Stalwart's export after the apply, lacks or holds with another value,
// and for each stored item that a reconcile's value lacks. It skips create operations.
func PlanDifferences(plan string, snapshot string) (string, bool) {
	snapshotStarts, ok := valueStarts(snapshot)
	if !ok {
		return "", false
	}
	// The snapshot holds an update's value as it is, and each item of another operation's value.
	var stored []Stored
	for _, snapshotStart := range snapshotStarts {
		operation, ok1 := memberText(snapshot, snapshotStart, "@type")
		object, ok2 := memberText(snapshot, snapshotStart, "object")
		value, ok3 := memberValue(snapshot, snapshotStart, "value")
		if !ok1 || !ok2 || !ok3 {
			return "", false
		}
		if operation == "update" {
			stored = append(stored, Stored{Object: object, Start: value})
			continue
		}
		items, ok := ReadEntries(snapshot, value)
		if !ok {
			return "", false
		}
		for _, item := range items {
			stored = append(stored, Stored{Object: object, Start: item.Start})
		}
	}
	planStarts, ok := valueStarts(plan)
	if !ok {
		return "", false
	}
	var lines []string
	for _, planStart := range planStarts {
		operation, ok1 := memberText(plan, planStart, "@type")
		object, ok2 := memberText(plan, planStart, "object")
		value, ok3 := memberValue(plan, planStart, "value")
		if !ok1 || !ok2 || !ok3 {
			return "", false
		}
		if operation == "create" {
			continue
		}
		var matchOn []string
		matchOnStart, found := memberValue(plan, planStart, "matchOn")
		if found {
			keys, ok := ItemStarts(plan, matchOnStart)
			if !ok {
				return "", false
			}
			for _, keyStart := range keys {
				key, ok := StringAt(plan, keyStart)
				if !ok {
					return "", false
				}
				matchOn = append(matchOn, key)
			}
		}
		// An update sets the one value of its object, and another operation each item of its value.
		var plannedItems []Entry
		if operation == "update" {
			plannedItems = append(plannedItems, Entry{Key: object, Start: value})
		} else {
			items, ok := ReadEntries(plan, value)
			if !ok {
				return "", false
			}
			for _, item := range items {
				plannedItems = append(plannedItems, Entry{Key: object + " " + item.Key, Start: item.Start})
			}
		}
		for _, item := range plannedItems {
			// The stored item with the fewest differences among those that match on matchOn stands for
			// the planned one.
			var best []string
			matched := false
			for _, candidate := range stored {
				if candidate.Object == object && matchesOn(plan, item.Start, snapshot, candidate.Start, matchOn) {
					candidateDifferences := differences(plan, item.Start, snapshot, candidate.Start, item.Key, maxDepth)
					if !matched || len(candidateDifferences) < len(best) {
						best = candidateDifferences
					}
					matched = true
				}
			}
			if !matched {
				best = append(best, item.Key+": not stored")
			}
			lines = append(lines, best...)
		}
		// A reconcile deletes every item its value lacks, so each stored item matches a planned one on
		// matchOn.
		if operation != "reconcile" {
			continue
		}
		for _, candidate := range stored {
			if candidate.Object != object {
				continue
			}
			if !slices.ContainsFunc(plannedItems, func(item Entry) bool {
				return matchesOn(plan, item.Start, snapshot, candidate.Start, matchOn)
			}) {
				label := object
				for _, key := range matchOn {
					// A member shows as its text when it is a string, nothing when it is missing or null, and
					// its compact JSON otherwise.
					label += " "
					start, found := memberValue(snapshot, candidate.Start, key)
					if found && byteAt(snapshot, start) != 'n' {
						if text, isString := StringAt(snapshot, start); isString {
							label += text
						} else {
							label += compact(snapshot, start)
						}
					}
				}
				lines = append(lines, label+": stored, and the plan's reconcile lacks it")
			}
		}
	}
	var out strings.Builder
	for _, line := range lines {
		out.WriteString(line + "\n")
	}
	return out.String(), true
}
