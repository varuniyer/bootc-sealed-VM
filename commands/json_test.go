package commands

import (
	"strings"
	"testing"
)

const jsonNestingLimit = 10000

func nestedArrays(nesting int) string {
	return strings.Repeat("[", nesting) + strings.Repeat("]", nesting)
}

func TestDocumentStartConformance(t *testing.T) {
	cases := []struct {
		name   string
		text   string
		accept bool
	}{
		{"object with space around", " \t\r\n{\"a\":1}\n", true},
		{"repeated key", `{"a":1,"a":2}`, true},
		{"null member", `{"a":null}`, true},
		{"four-byte UTF-8", `{"a":"😀"}`, true},
		{"surrogate pair", `{"a":"\ud83d\ude00"}`, true},
		{"nesting at the limit", nestedArrays(jsonNestingLimit), true},
		{"nesting past the limit", nestedArrays(jsonNestingLimit+1), false},
		{"invalid UTF-8", "{\"a\":\"\xff\"}", false},
		{"overlong UTF-8", "{\"a\":\"\xc0\x80\"}", false},
		{"lone high surrogate", `{"a":"\ud800"}`, false},
		{"lone low surrogate", `{"a":"\udc00"}`, false},
		{"leading zero", `[01]`, false},
		{"trailing comma", `{"a":1,}`, false},
		{"single quotes", `{'a':1}`, false},
		{"trailing text", `{"a":1} x`, false},
		{"two values", `1 2`, false},
		{"literal then text", `nullx`, false},
		{"byte order mark", "\xef\xbb\xbf{}", false},
		{"control character in string", "[\"\x01\"]", false},
		{"NaN", `[NaN]`, false},
		{"empty text", ``, false},
	}
	for _, c := range cases {
		if _, ok := DocumentStart(c.text); ok != c.accept {
			t.Errorf("%s: DocumentStart accepted %v, want %v", c.name, ok, c.accept)
		}
	}
}

func TestReadersAgreeOnOneDocument(t *testing.T) {
	text := ` {"a" : [1, {"b":null}], "a":"xé", "c":{}} `
	start, ok := DocumentStart(text)
	if !ok || start != 1 {
		t.Fatalf("DocumentStart = %d, %v", start, ok)
	}
	entries, ok := ReadEntries(text, start)
	if !ok || len(entries) != 3 {
		t.Fatalf("ReadEntries = %v, %v", entries, ok)
	}
	last, _ := EntryStart(entries, "a")
	if got, ok := StringAt(text, last); !ok || got != "xé" {
		t.Errorf("last value of a = %q, %v", got, ok)
	}
	first, _ := ItemStarts(text, entries[0].Start)
	if len(first) != 2 || text[first[1]] != '{' {
		t.Errorf("ItemStarts = %v", first)
	}
	members, ok := readRecord(text, start)
	if !ok || len(members) != 3 || members[0].Value.Kind != '[' || members[2].Value.Kind != '{' {
		t.Errorf("readRecord = %v, %v", members, ok)
	}
	if members, ok := readRecord("null", 0); !ok || len(members) != 0 {
		t.Errorf("readRecord(null) = %v, %v", members, ok)
	}
	if _, ok := readRecord("[]", 0); ok {
		t.Error("readRecord accepted an array")
	}
	out, ok := appendCompact(nil, ` { "k" : [ 1.0e0 , "a\/b" ] , "k":true } `, 1)
	if !ok || string(out) != `{"k":[1,"a/b"],"k":true}` {
		t.Errorf("appendCompact = %q, %v", out, ok)
	}
	starts, ok := valueStarts("{\"a\":1}{\"b\":2}\n 3 ")
	if !ok || len(starts) != 3 || starts[1] != 7 || starts[2] != 16 {
		t.Errorf("valueStarts = %v, %v", starts, ok)
	}
}
