package commands

import "time"

func tailscale(arguments ...string) []string {
	return append([]string{"/usr/bin/tailscale", "--socket=/run/tailscale/tailscaled.sock"}, arguments...)
}

// tailscaleStatus returns the text of member in the node's status, a JSON object, and fails when the
// status command fails. found reports whether the status holds member as a string.
func tailscaleStatus(member string) (text string, found bool, ok bool) {
	status, ok := commandOutput(tailscale("status", "--json", "--peers=false"))
	if !ok {
		return "", false, false
	}
	if start, isObject := DocumentStart(status); isObject {
		text, found = memberText(status, start, member)
	}
	return text, found, true
}

// TailscaleUp retries the join until tailscale accepts it.
func TailscaleUp() bool {
	for {
		// The auth key is for one use, and tailscale receives its file's name. A node that holds a
		// login takes none.
		if state, _, ok := tailscaleStatus("BackendState"); ok {
			arguments := []string{"up", "--accept-dns=false", "--netfilter-mode=off", "--hostname=sealed-go-linux-vm", "--timeout=30s"}
			if fileHoldsBytes(tailscaleAuthKey) && state == "NeedsLogin" {
				arguments = append(arguments, "--auth-key=file:"+tailscaleAuthKey)
			}
			if runCommand(tailscale(arguments...)) {
				break
			}
		}
		pause(5 * time.Second)
	}
	// Each server answers under the MagicDNS name of its own Tailscale Service, where tailscaled ends
	// TLS for david and solomail, which take plain connections on Unix sockets.
	const backends = "unix:/run/tailnet-backends"
	for _, serve := range [][]string{
		{"--service=svc:david", "--https=443", backends + "/david"},
		{"--service=svc:solomail", "--tls-terminated-tcp=465", backends + "/submission"},
		{"--service=svc:solomail", "--tls-terminated-tcp=993", backends + "/imap"},
		{"--service=svc:gologdb", "--tcp=7001", backends + "/gologdb"},
	} {
		if !runCommand(tailscale(append([]string{"serve"}, serve...)...)) {
			return false
		}
	}
	// gologdb ends its own TLS under a certificate that the node gets once the tailnet approves it as
	// the Service's host. gologdb reads both files at its start and restarts until they exist.
	suffix, found, ok := tailscaleStatus("MagicDNSSuffix")
	if !ok || !found || suffix == "" {
		logLine("The node's status holds no MagicDNS suffix.")
		return false
	}
	for !runCommand(tailscale("cert", "--cert-file=/run/gologdb/certificate.pem", "--key-file=/run/gologdb/key.pem", "gologdb."+suffix)) {
		pause(time.Minute)
	}
	if !changeOwner("/run/gologdb/key.pem", gologdbUser) {
		logLine("Giving /run/gologdb/key.pem to gologdb failed.")
		return false
	}
	return true
}
