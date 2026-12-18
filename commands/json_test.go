package commands

import (
	"math/big"
	"math/rand"
	"strings"
	"testing"
)

const jsonNestingLimit = 10000

func nestedArrays(nesting int, inner string) string {
	return strings.Repeat("[", nesting) + inner + strings.Repeat("]", nesting)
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
		{"nesting at the limit", nestedArrays(jsonNestingLimit, ""), true},
		{"nesting past the limit", nestedArrays(jsonNestingLimit+1, ""), false},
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

func TestAppendNumberSpellsEachValueOnceAndExactly(t *testing.T) {
	random := rand.New(rand.NewSource(5))
	spellings := map[string]*big.Rat{}
	for n := 0; n < 100000; n++ {
		whole := "0"
		if random.Intn(4) != 0 {
			whole = string(byte('1'+random.Intn(9))) + randomDigits(random, random.Intn(6))
		}
		literal := whole
		if random.Intn(2) == 0 {
			literal += "." + randomDigits(random, 1+random.Intn(4))
		}
		if random.Intn(2) == 0 {
			literal += []string{"e", "E"}[random.Intn(2)] + []string{"", "+", "-"}[random.Intn(3)] + randomDigits(random, 1)
		}
		if random.Intn(5) == 0 {
			literal = "-" + literal
		}
		value, ok := new(big.Rat).SetString(literal)
		if !ok {
			t.Fatalf("test bug: %q", literal)
		}
		spelling := string(appendNumber(nil, literal))
		// The spelling is the same number, and a number has one spelling.
		got, ok := new(big.Rat).SetString(spelling)
		if !ok || got.Cmp(value) != 0 {
			t.Fatalf("appendNumber(%q) = %q, which is another number", literal, spelling)
		}
		if previous, seen := spellings[spelling]; seen && previous.Cmp(value) != 0 {
			t.Fatalf("%q spells two values", spelling)
		}
		spellings[spelling] = value
		if again := string(appendNumber(nil, spelling)); again != spelling {
			t.Fatalf("appendNumber is not stable: %q gives %q then %q", literal, spelling, again)
		}
	}
	byValue := map[string]string{}
	for spelling, value := range spellings {
		if other, seen := byValue[value.RatString()]; seen && other != spelling {
			t.Fatalf("the value %s has the spellings %q and %q", value.RatString(), other, spelling)
		}
		byValue[value.RatString()] = spelling
	}
	for literal, want := range map[string]string{"5.0": "5", "-0": "0", "1e2": "100", "1.5": "1.5", "12.5e-1": "1.25", "0e5": "0", "1e18": "1000000000000000000", "1.5e300": "15e299", "1e400": "1e400", "1e-400": "1e-400", "-5e-1": "-0.5", "1e20": "100000000000000000000", "1e21": "1e21", "1e-20": "0.00000000000000000001", "1e-21": "0.000000000000000000001", "1e-22": "1e-22"} {
		if got := string(appendNumber(nil, literal)); got != want {
			t.Errorf("appendNumber(%q) = %q, want %q", literal, got, want)
		}
	}
}

func TestAppendQuotedRoundTrips(t *testing.T) {
	random := rand.New(rand.NewSource(6))
	pieces := []string{"a", "\"", "\\", "\n", "\t", "\r", "\x00", "\x01", "\x1f", "\x7f", "é", "😀", " ", "/", "</script>"}
	for n := 0; n < 20000; n++ {
		var sb strings.Builder
		for i := random.Intn(8); i > 0; i-- {
			sb.WriteString(pieces[random.Intn(len(pieces))])
		}
		text := sb.String()
		quoted := string(AppendQuoted(nil, text))
		start, ok := DocumentStart(quoted)
		if !ok || start != 0 {
			t.Fatalf("AppendQuoted(%q) = %q is no JSON string", text, quoted)
		}
		got, ok := StringAt(quoted, 0)
		if !ok || got != text {
			t.Fatalf("AppendQuoted(%q) reads back as %q", text, got)
		}
	}
	if got := string(AppendQuoted([]byte("x:"), "a\"\n\x01")); got != `x:"a\"\n\u0001"` {
		t.Errorf("AppendQuoted appends %q", got)
	}
}

func TestSameDocument(t *testing.T) {
	a := `{"a":1,"b":[1,2,{"c":null}],"d":{"x":1,"y":2}}`
	cases := []struct {
		a, b string
		want bool
	}{
		{a, `{"d":{"y":2,"x":1.0},"b":[1,2,{"c":null}],"a":1e0}`, true},
		{a, ` ` + a + "\n", true},
		{a, `{"a":1,"b":[1,2,{"c":null}]}`, false},
		{a, `{"a":1,"a":2,"b":[1,2,{"c":null}],"d":{"x":1,"y":2}}`, false},
		{`{"a":1,"a":2}`, `{"a":2}`, true},
		{a, `{"a":1,"b":[2,1,{"c":null}],"d":{"x":1,"y":2}}`, false},
		{a, `[1]`, false},
		{`1`, `1.0`, true},
		{`"a"`, `"a"`, true},
		{`null`, `null`, true},
		{`null`, `false`, false},
		{`true`, `true`, true},
		{`true`, `"true"`, false},
		{`1 2`, `1`, false},
		{`1`, `1 2`, false},
		{`[]`, `{}`, false},
		{`{}`, `{}`, true},
		{`[1]`, `[1,2]`, false},
		{`{"a":null}`, `{}`, false},
		{`{`, `{`, false},
		{``, ``, false},
		{`"\ud800"`, `"\ud800"`, false},
	}
	for _, c := range cases {
		if got := SameDocument(c.a, c.b); got != c.want {
			t.Errorf("SameDocument(%q, %q) = %v, want %v", c.a, c.b, got, c.want)
		}
		if got := SameDocument(c.b, c.a); got != c.want {
			t.Errorf("SameDocument(%q, %q) = %v, want %v", c.b, c.a, got, c.want)
		}
	}
}

func TestSameDocumentAtJSONNestingLimit(t *testing.T) {
	document := nestedArrays(jsonNestingLimit, "0")
	if !SameDocument(document, nestedArrays(jsonNestingLimit, "0.0")) {
		t.Error("equal values at jsonNestingLimit compared unequal")
	}
	if SameDocument(document, nestedArrays(jsonNestingLimit, "1")) {
		t.Error("distinct values at jsonNestingLimit compared equal")
	}
}

func TestObjectEntriesAndEntryString(t *testing.T) {
	text := `{"a":"x","b":null,"a":"y","c":1}`
	entries, ok := ObjectEntries(text, 0)
	if !ok || len(entries) != 4 {
		t.Fatalf("ObjectEntries gave %v, %v", entries, ok)
	}
	for key, want := range map[string]string{"a": "y", "b": "", "missing": ""} {
		if got, ok := EntryString(text, entries, key); !ok || got != want {
			t.Errorf("EntryString(%q) = %q, %v, want %q", key, got, ok, want)
		}
	}
	if _, ok := EntryString(text, entries, "c"); ok {
		t.Error("EntryString read a number as a string")
	}
	if entries, ok := ObjectEntries(`null`, 0); !ok || len(entries) != 0 {
		t.Errorf("null gave %v, %v", entries, ok)
	}
	for _, bad := range []string{`[]`, `1`, `"a"`, `{"a":`, `true`} {
		if _, ok := ObjectEntries(bad, 0); ok {
			t.Errorf("ObjectEntries accepted %q", bad)
		}
	}
}
