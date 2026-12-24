package sources

import "testing"

func TestHash(t *testing.T) {
	// The digest is sha256sum of the lines go1.27.5, aaa, and bbb.
	if got, want := Hash("go1.27.5", []string{"aaa", "bbb"}), "762cedec94c9a22eddebb044f05372ed749e74f4b4b11dd98249eb489694adc1"; got != want {
		t.Errorf("Hash = %s, want %s", got, want)
	}
}
