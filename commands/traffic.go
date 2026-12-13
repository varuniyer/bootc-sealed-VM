package commands

import (
	"regexp"
	"slices"
	"strconv"
)

// maxCount is the largest number of 18 digits, which readCounters reads, and an hour's total that would pass it
// stays at it.
const maxCount = 999999999999999999

// Counter holds the kernel's counts of the bytes the VM sent to and received from the peer of
// PublicKey.
type Counter struct {
	PublicKey string
	Sent      int
	Received  int
}

// Total holds the bytes the VM sent to and received from a peer in an hour. Name is the name that
// peer-names records for the peer, or its public key when it records none.
type Total struct {
	Name     string
	Sent     int
	Received int
}

// increase returns how far a counter rose from previous to current. A counter below its previous
// value started again from zero, so its whole value is the increase.
func increase(current int, previous int) int {
	if current >= previous {
		return current - previous
	}
	return current
}

// addCount returns the sum of two counts, and maxCount when the sum is larger.
func addCount(a int, b int) int {
	if a > maxCount-b {
		return maxCount
	}
	return a + b
}

// logTotals logs the line of each total of hour, like 2026-12-04T13:00Z laptop sent=1203462
// received=88120.
func logTotals(hour string, totals []Total) {
	for _, total := range totals {
		logLine(hour + " " + total.Name + " sent=" + strconv.Itoa(total.Sent) + " received=" + strconv.Itoa(total.Received))
	}
}

// counterLine is a peer's key, the bytes received from it, and the bytes sent to it between tabs,
// and wholeCounters is the text of wg show transfer, one counterLine for each peer.
const counterLinePattern = `([^\t\n]*)\t([0-9]{1,18})\t([0-9]{1,18})\n`

var (
	counterLine   = regexp.MustCompile(counterLinePattern)
	wholeCounters = regexp.MustCompile(`\A(?:` + counterLinePattern + `)*\z`)
)

// readCounters returns the kernel's transfer counters of wg0's peers. Each line of wg show transfer
// holds a peer's key, the bytes received from it, and the bytes sent to it between tabs.
func readCounters() ([]Counter, bool) {
	s, ok := wgTransfer()
	if !ok {
		return nil, false
	}
	if !wholeCounters.MatchString(s) {
		logLine("wg show transfer printed a line that is no peer's counters.")
		return nil, false
	}
	var counters []Counter
	for _, line := range counterLine.FindAllStringSubmatch(s, -1) {
		// The pattern admits 18 digits at most, which an int holds.
		received, _ := strconv.Atoi(line[2])
		sent, _ := strconv.Atoi(line[3])
		counters = append(counters, Counter{PublicKey: line[1], Sent: sent, Received: received})
	}
	return counters, true
}

// LogTraffic logs each UTC hour's totals of the minutes' samples. The first sample is the baseline,
// because the counters keep running while the service restarts. A stop and a failed sample log
// the hour's totals so far, and LogTraffic returns true for a stop.
func LogTraffic() bool {
	hour := currentHour()
	counters, ok := readCounters()
	if !ok {
		return false
	}
	var totals []Total
	stopped := false
	for {
		if !waitMinute() {
			stopped = true
			break
		}
		sampled, ok := readCounters()
		if !ok {
			break
		}
		namesText, ok := readFile(peerNamesPath)
		if !ok {
			break
		}
		names, ok := readRecordDocument(namesText)
		if !ok {
			logLine("The peer names are not one JSON object.")
			break
		}
		for _, counter := range sampled {
			// A peer without earlier counters starts from zero, which is where the kernel starts them.
			before := Counter{}
			for _, earlier := range counters {
				if earlier.PublicKey == counter.PublicKey {
					before = earlier
				}
			}
			sent := increase(counter.Sent, before.Sent)
			received := increase(counter.Received, before.Received)
			if sent+received > 0 {
				// A peer without a recorded name is counted under its key.
				name := text(field(names, counter.PublicKey))
				if name == "" {
					name = counter.PublicKey
				}
				k := slices.IndexFunc(totals, func(t Total) bool { return t.Name == name })
				if k >= 0 {
					totals[k] = Total{Name: name, Sent: addCount(totals[k].Sent, sent), Received: addCount(totals[k].Received, received)}
				} else {
					totals = append(totals, Total{Name: name, Sent: sent, Received: received})
				}
			}
		}
		counters = sampled
		sampleHour := currentHour()
		if sampleHour != hour {
			logTotals(hour, totals)
			totals = nil
			hour = sampleHour
		}
	}
	logTotals(hour, totals)
	return stopped
}
