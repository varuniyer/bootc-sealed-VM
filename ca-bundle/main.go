// Command ca-bundle writes the certificates of Mozilla's trust store as PEM to the file of its argument, from the Go team's
// module, whose content the Go checksum database authenticates. The stage that runs it takes the module's latest.
package main

import (
	"encoding/pem"
	"errors"
	"os"

	"golang.org/x/crypto/x509roots/fallback/bundle"
)

func main() {
	err := errors.New("usage: ca-bundle <file>")
	if len(os.Args) == 2 {
		// A PEM file cannot state a root's distrust-after date, so it holds the root without one.
		var certificates []byte
		for root := range bundle.Roots() {
			certificates = append(certificates, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: root.Certificate})...)
		}
		err = os.WriteFile(os.Args[1], certificates, 0o666)
	}
	if err != nil {
		os.Stderr.WriteString("ca-bundle: " + err.Error() + "\n")
		os.Exit(1)
	}
}
