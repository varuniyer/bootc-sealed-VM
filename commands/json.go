// Package commands holds the JSON reader and writer and the command code that script-utils runs.
package commands

import (
	"bytes"
	"encoding/json/jsontext"
	"io"
	"math/big"
	"slices"
	"strconv"
	"strings"
)

// Value is one JSON value, read one level deep. Kind is the value's first character, with '0' for
// every number. Text holds a string's text or a number's literal.
type Value struct {
	Kind byte
	Text string
}

// byteAt returns s[i], and 0, which no JSON text holds outside a string, when s ends before i.
func byteAt(s string, i int) byte {
	if i < len(s) {
		return s[i]
	}
	return 0
}

// AppendQuoted appends text as a JSON string, with an escape for the quotation mark, the
// backslash, and each byte below 0x20.
func AppendQuoted(out []byte, text string) []byte {
	out = append(out, '"')
	for i := range len(text) {
		switch c := text[i]; c {
		case '"', '\\':
			out = append(out, '\\', c)
		case '\b':
			out = append(out, `\b`...)
		case '\f':
			out = append(out, `\f`...)
		case '\n':
			out = append(out, `\n`...)
		case '\r':
			out = append(out, `\r`...)
		case '\t':
			out = append(out, `\t`...)
		default:
			if c < 0x20 {
				out = append(out, `\u00`...)
				out = append(out, "0123456789abcdef"[c/16], "0123456789abcdef"[c%16])
			} else {
				out = append(out, c)
			}
		}
	}
	return append(out, '"')
}

// Entry is one member of a JSON object: its key, and the index where its value starts.
type Entry struct {
	Key   string
	Start int
}

// EntryStart returns where the value of key's last entry starts, and fails when no entry has key.
func EntryStart(entries []Entry, key string) (int, bool) {
	for _, entry := range slices.Backward(entries) {
		if entry.Key == key {
			return entry.Start, true
		}
	}
	return 0, false
}

// memberText returns the text of key's last member in the object at s[i], and fails when s[i]
// starts no object or that member is no string.
func memberText(s string, i int, key string) (string, bool) {
	entries, ok := ReadEntries(s, i)
	if !ok {
		return "", false
	}
	return entryText(s, entries, key)
}

// memberValue returns where the value of key's last member in the object at s[i] starts, and
// fails when s[i] starts no object or no member has key.
func memberValue(s string, i int, key string) (int, bool) {
	entries, ok := ReadEntries(s, i)
	if !ok {
		return 0, false
	}
	return EntryStart(entries, key)
}

// appendNumber appends the number that literal, a JSON number, writes, spelled in the one way that its
// value takes, so two literals of one value compare as equal text. It keeps the bytes of each integer literal other than -0 that has no fraction, no
// exponent, no leading zero, and at most 20 zeros at its end.
func appendNumber(out []byte, literal string) []byte {
	mantissa, exponentText := literal, ""
	if i := strings.IndexAny(literal, "eE"); i >= 0 {
		mantissa, exponentText = literal[:i], literal[i+1:]
	}
	whole, fractionDigits, _ := strings.Cut(strings.TrimPrefix(mantissa, "-"), ".")
	digits := strings.TrimLeft(whole+fractionDigits, "0")
	if digits == "" {
		return append(out, '0')
	}
	if literal[0] == '-' {
		out = append(out, '-')
	}
	significantDigits := strings.TrimRight(digits, "0")
	// The value's exponent is the literal's exponent plus the zeros trimmed from the digits' end,
	// less the fraction's length.
	exponent := new(big.Int)
	if digitsText := strings.TrimLeft(exponentText, "+-0"); digitsText != "" {
		exponent.SetString(digitsText, 10)
		if exponentText[0] == '-' {
			exponent.Neg(exponent)
		}
	}
	exponent.Add(exponent, big.NewInt(int64(len(digits)-len(significantDigits)-len(fractionDigits))))
	if !exponent.IsInt64() {
		return append(out, significantDigits+"e"+exponent.String()...)
	}
	e := int(exponent.Int64())
	switch {
	case e >= 0 && e <= 20:
		return append(append(out, significantDigits...), strings.Repeat("0", e)...)
	case e > 20:
		return append(out, significantDigits+"e"+strconv.Itoa(e)...)
	case -e < len(significantDigits):
		return append(out, significantDigits[:len(significantDigits)+e]+"."+significantDigits[len(significantDigits)+e:]...)
	case -e-len(significantDigits) <= 20:
		return append(append(out, "0."...), strings.Repeat("0", -e-len(significantDigits))+significantDigits...)
	}
	return append(out, significantDigits+"e"+strconv.Itoa(e)...)
}

// isPrintable reports whether text is printable ASCII, which AppendQuoted writes as a JSON string
// of the same text.
func isPrintable(text string) bool {
	return !strings.ContainsFunc(text, func(r rune) bool { return r < 0x20 || r > 0x7E })
}

func quote(text string) string {
	return string(AppendQuoted(nil, text))
}

// newDecoder returns a decoder over s from index i. It accepts a repeated key, requires valid UTF-8
// (RFC 3629) in a string and no lone surrogate escape, and refuses nesting past the limit of the
// jsontext package, three points that RFC 8259 leaves to the reader.
func newDecoder(s string, i int) *jsontext.Decoder {
	return jsontext.NewDecoder(strings.NewReader(s[min(i, len(s)):]), jsontext.AllowDuplicateNames(true))
}

// scalarValue returns the value of a string, number, or literal token.
func scalarValue(token jsontext.Token) Value {
	kind := byte(token.Kind())
	if kind == '"' || kind == '0' {
		return Value{Kind: kind, Text: token.String()}
	}
	return Value{Kind: kind}
}

// ReadScalar reads the string, number, or literal at s[i].
func ReadScalar(s string, i int) (Value, bool) {
	token, err := newDecoder(s, i).ReadToken()
	if err != nil || token.Kind() == '{' || token.Kind() == '[' {
		return Value{}, false
	}
	return scalarValue(token), true
}

// DocumentStart returns the index of the value that s holds whole, with space around it.
func DocumentStart(s string) (int, bool) {
	start := len(s) - len(strings.TrimLeft(s, " \t\n\r"))
	decoder := newDecoder(s, start)
	if decoder.SkipValue() != nil {
		return start, false
	}
	_, err := decoder.ReadToken()
	return start, err == io.EOF
}

// ReadEntries returns the entries of the object at s[i], and fails when s[i] starts no object.
func ReadEntries(s string, i int) ([]Entry, bool) {
	var entries []Entry
	decoder := newDecoder(s, i)
	if token, err := decoder.ReadToken(); err != nil || token.Kind() != '{' {
		return entries, false
	}
	for decoder.PeekKind() != '}' {
		token, err := decoder.ReadToken()
		if err != nil {
			return entries, false
		}
		// A token's String is void after the next read, so the key is copied first.
		key := token.String()
		value, err := decoder.ReadValue()
		if err != nil {
			return entries, false
		}
		entries = append(entries, Entry{Key: key, Start: i + int(decoder.InputOffset()) - len(value)})
	}
	return entries, true
}

// ObjectEntries returns the entries of the object at s[i], and none when s[i] holds null.
func ObjectEntries(s string, i int) ([]Entry, bool) {
	if byteAt(s, i) == 'n' {
		return nil, true
	}
	return ReadEntries(s, i)
}

// EntryString returns the string of key's last entry in entries of s, and an empty one when no
// entry has key or its value is null, as encoding/json leaves a missing or null field.
func EntryString(s string, entries []Entry, key string) (string, bool) {
	start, found := EntryStart(entries, key)
	if !found || byteAt(s, start) == 'n' {
		return "", true
	}
	return StringAt(s, start)
}

// ItemStarts returns the index where each item of the array at s[i] starts, and fails when s[i]
// starts no array.
func ItemStarts(s string, i int) ([]int, bool) {
	var starts []int
	decoder := newDecoder(s, i)
	if token, err := decoder.ReadToken(); err != nil || token.Kind() != '[' {
		return starts, false
	}
	for decoder.PeekKind() != ']' {
		value, err := decoder.ReadValue()
		if err != nil {
			return starts, false
		}
		starts = append(starts, i+int(decoder.InputOffset())-len(value))
	}
	return starts, true
}

// StringAt returns the text of the string at s[i], and fails when s[i] starts no string.
func StringAt(s string, i int) (string, bool) {
	value, ok := ReadScalar(s, i)
	return value.Text, ok && value.Kind == '"'
}

// appendCompact appends the value at s[i] without space, with each string as AppendQuoted and each
// number as appendNumber writes it.
func appendCompact(out []byte, s string, i int) ([]byte, bool) {
	var written bytes.Buffer
	encoder := jsontext.NewEncoder(&written, jsontext.AllowDuplicateNames(true))
	decoder := newDecoder(s, i)
	depth := 0
	for {
		token, err := decoder.ReadToken()
		if err != nil {
			return out, false
		}
		switch token.Kind() {
		case '"':
			err = encoder.WriteValue(AppendQuoted(nil, token.String()))
		case '0':
			err = encoder.WriteValue(appendNumber(nil, token.String()))
		case '{', '[':
			depth++
			err = encoder.WriteToken(token)
		case '}', ']':
			depth--
			err = encoder.WriteToken(token)
		default:
			err = encoder.WriteToken(token)
		}
		if err != nil {
			return out, false
		}
		if depth == 0 {
			// The encoder ends a top-level value with a newline.
			return append(out, bytes.TrimSuffix(written.Bytes(), []byte{'\n'})...), true
		}
	}
}

// ParseInteger returns the value of the number literal that ReadScalar accepted, when that value
// is an integer from 0 whose digits integerText matches. The value is the number's, as RFC 8259 reads it, so
// 5, 5.0, 5e0, and 50e-1 each write 5.
func ParseInteger(literal string) (int, bool) {
	// appendNumber spells an integer of that range with its digits alone, and any other value with a
	// sign, a point, or an exponent.
	spelling := string(appendNumber(nil, literal))
	if !integerText.MatchString(spelling) {
		return 0, false
	}
	n, _ := strconv.Atoi(spelling)
	return n, true
}

// sameValue reports whether the value at a[i] equals the value at b[k], as values and not as
// texts: two numbers are equal when appendNumber writes them the same, and two objects when they
// have the same keys and each key's last values are equal.
func sameValue(a string, i int, b string, k int) bool {
	if byteAt(a, i) == '[' {
		aItems, ok1 := ItemStarts(a, i)
		bItems, ok2 := ItemStarts(b, k)
		if !ok1 || !ok2 || len(aItems) != len(bItems) {
			return false
		}
		for n := range aItems {
			if !sameValue(a, aItems[n], b, bItems[n]) {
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
			if !found || !sameValue(a, aStart, b, bStart) {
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
	return ok1 && ok2 && sameValue(a, aStart, b, bStart)
}
