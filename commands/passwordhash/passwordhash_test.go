package passwordhash

import "testing"

func TestFormat(t *testing.T) {
	for solomail, want := range map[bool]string{false: "pbkdf2-sha256$600000$c2FsdA$a2V5", true: "$pbkdf2-sha256$i=600000$c2FsdA$a2V5"} {
		if got := Format(solomail, []byte("salt"), []byte("key")); got != want {
			t.Errorf("Format(%v) = %q, want %q", solomail, got, want)
		}
	}
}
