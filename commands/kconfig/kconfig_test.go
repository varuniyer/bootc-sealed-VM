package kconfig

import "testing"

func TestMergeReplacesEachStatedOption(t *testing.T) {
	configuration := "# A comment\nCONFIG_A=y\nCONFIG_AB=y\n# CONFIG_B is not set\nCONFIG_C=m\n"
	fragment := "# CONFIG_A is not set\nCONFIG_B=y\n"
	want := "# A comment\nCONFIG_AB=y\nCONFIG_C=m\n# CONFIG_A is not set\nCONFIG_B=y\n"
	if got := merge(configuration, fragment); got != want {
		t.Errorf("merge = %q", got)
	}
}
