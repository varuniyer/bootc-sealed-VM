package commands

import (
	"regexp"
	"slices"
	"strconv"
)

const (
	presharedKeysPath = "/run/wireguard/device-preshared-keys"
	privateKeyPath    = "/run/wireguard/private-key"
	jobPeersPath      = "/run/wireguard/job-peers"
	peerNamesPath     = "/run/wireguard/peer-names"
)

// A project's view runs its functions in the query's session as wireguard_sync. The search_path
// and the pg_catalog names keep the query's functions PostgreSQL's own, and the timeouts end a
// view that sleeps or waits for a lock.
const (
	jobPeersOptions = "-c search_path=pg_catalog -c statement_timeout=15s -c lock_timeout=5s"
	jobPeersQuery   = "SELECT coalesce(pg_catalog.json_agg(pg_catalog.json_build_object('block', block, 'job_number', job_number, 'public_key', public_key, 'preshared_key', preshared_key)), '[]') FROM wireguard.job_peers()"
)

// replaceFile writes text to path through a new file beside it, so a reader sees the old file or
// the new one.
func replaceFile(path string, text string) bool {
	return writeFile(path+".new", text) && rename(path+".new", path)
}

// octet is a decimal number from 0 to 255 with no leading zero. deviceAddress is an IPv4 address in
// 10.0.0.0/16.
const octet = `(?:25[0-5]|2[0-4][0-9]|1[0-9]{2}|[1-9][0-9]|[0-9])`

var deviceAddress = regexp.MustCompile(`\A10\.0\.` + octet + `\.` + octet + `\z`)

// Sync applies wg0's key, port, and peers: the wireguard-devices parameter's devices and the jobs
// that each project's wireguard_peers view admits now (see bootstrap.sql). While the job query
// fails, wg0 keeps the last answer's jobs. It reports whether every step succeeded.
func Sync() bool {
	devicesText, ok := fetchParameter("wireguard-devices")
	if !ok {
		return false
	}
	presharedKeysText, ok := readFile(presharedKeysPath)
	if !ok {
		return false
	}
	// wg prints a private key that it rejects, so a malformed one stops the sync here.
	privateKey, ok := readFile(privateKeyPath)
	if !ok {
		return false
	}
	if !IsWireguardKey(privateKey) {
		logLine("The private key of wg0 is malformed.")
		return false
	}
	port, ok := lookupEnv("WIREGUARD_PORT")
	if !ok {
		logLine("WIREGUARD_PORT is not set.")
		return false
	}
	// ParseUint rejects sign prefixes, so only decimal digits from port reach wg.
	if portNumber, err := strconv.ParseUint(port, 10, 16); err != nil || portNumber == 0 {
		logLine("WIREGUARD_PORT must be a decimal port from 1 to 65535.")
		return false
	}
	presharedKeys, ok := readRecordDocument(presharedKeysText)
	if !ok {
		logLine("The device preshared keys are not one JSON object.")
		return false
	}
	// The parameter is an object of each device's name to an object that holds its public_key and
	// address.
	var devices []Peer
	var entries []Entry
	start, parsed := DocumentStart(devicesText)
	if parsed {
		entries, parsed = ReadEntries(devicesText, start)
	}
	for n := 0; parsed && n < len(entries); n++ {
		name := entries[n].Key
		device, ok := readRecord(devicesText, entries[n].Start)
		if !ok {
			parsed = false
			break
		}
		// wg reads an address as configuration text, so a device keeps its address only as
		// an IPv4 address in 10.0.0.0/16.
		candidate := text(field(device, "address"))
		address := ""
		if deviceAddress.MatchString(candidate) {
			address = candidate
		}
		peer := Peer{Name: name, PublicKey: text(field(device, "public_key")), PresharedKey: text(field(presharedKeys, name)), Address: address}
		// A name that the parameter repeats keeps its first place and its last value.
		if j := slices.IndexFunc(devices, func(d Peer) bool { return d.Name == name }); j >= 0 {
			devices[j] = peer
		} else {
			devices = append(devices, peer)
		}
	}
	if !parsed {
		logLine("The wireguard-devices parameter is not a JSON object of objects.")
		return false
	}

	// wg addconf leaves wg0's other peers as they are, so each job keeps its session, and wg0
	// holds its key, its port, and the devices before the job query, which can last until the
	// unit's TimeoutStartSec.
	if !wg("addconf", configuration(privateKey, port, selectPeers(devices, nil))) {
		return false
	}
	// job-peers holds the query's last answer since boot, so a failed query leaves each job its
	// tunnel, and an answer without jobs removes them all.
	answer, ok := psql(jobPeersOptions, "experiments", "wireguard_sync", jobPeersQuery)
	if !ok {
		logLine("The job query failed, so wg0's jobs stay as they are.")
	} else if !replaceFile(jobPeersPath, answer) {
		return false
	}
	// No job-peers exists before a boot's first answer, which is an array of objects.
	var jobs []Peer
	if fileExists(jobPeersPath) {
		jobsText, ok := readFile(jobPeersPath)
		if !ok {
			return false
		}
		var starts []int
		start, parsed = DocumentStart(jobsText)
		if parsed {
			starts, parsed = ItemStarts(jobsText, start)
		}
		for n := 0; parsed && n < len(starts); n++ {
			job, ok := readRecord(jobsText, starts[n])
			if !ok {
				parsed = false
				break
			}
			// A job's address is 10.<block>.0.0 plus its job number, and "" unless both are
			// integers in their ranges.
			block := field(job, "block")
			jobNumber := field(job, "job_number")
			address := ""
			if block.Kind == '0' && jobNumber.Kind == '0' {
				blockNumber, ok := ParseInteger(block.Text)
				if ok && 1 <= blockNumber && blockNumber <= 255 {
					number, ok := ParseInteger(jobNumber.Text)
					if ok && 1 <= number && number <= 65535 {
						address = "10." + strconv.Itoa(blockNumber) + "." + strconv.Itoa(number/256) + "." + strconv.Itoa(number%256)
					}
				}
			}
			jobs = append(jobs, Peer{Name: "job-" + nameText(block) + "-" + nameText(jobNumber), PublicKey: text(field(job, "public_key")),
				PresharedKey: text(field(job, "preshared_key")), Address: address})
		}
		if !parsed {
			logLine("The job peers are not a JSON array of objects.")
			return false
		}
	}
	applied := selectPeers(devices, jobs)
	for _, name := range appendSkipped(appendSkipped(nil, devices, applied), jobs, applied) {
		logLine("wireguard-sync skipped the peer " + name + ": its key, preshared key, or address is missing or malformed, or another peer holds its key.")
	}
	if !wg("syncconf", configuration(privateKey, port, applied)) {
		return false
	}
	// peer-names is an object of each applied peer's public key to its name, which
	// wireguard-peer-traffic reads. A key that two peers hold keeps its first place and its last
	// name.
	names := []byte("{")
	for i, peer := range applied {
		if holds(applied[:i], peer.PublicKey) {
			continue
		}
		if len(names) > 1 {
			names = append(names, ',')
		}
		names = AppendQuoted(names, peer.PublicKey)
		names = append(names, ':')
		name := ""
		for _, other := range applied {
			if other.PublicKey == peer.PublicKey {
				name = other.Name
			}
		}
		names = AppendQuoted(names, name)
	}
	return replaceFile(peerNamesPath, string(append(names, "}\n"...)))
}
