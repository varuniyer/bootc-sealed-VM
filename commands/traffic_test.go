package commands

import (
	"math/big"
	"math/rand"
	"strconv"
	"strings"
	"testing"
)

func TestIncrease(t *testing.T) {
	cases := []struct{ current, previous, want int }{
		{150, 100, 50}, {100, 100, 0}, {0, 0, 0}, {10, 100, 10}, {0, 5, 0}, {maxCount, 0, maxCount}, {maxCount, maxCount, 0}, {3, maxCount, 3},
	}
	for _, c := range cases {
		if got := increase(c.current, c.previous); got != c.want {
			t.Errorf("increase(%d, %d) = %d, want %d", c.current, c.previous, got, c.want)
		}
	}
}

func TestAddCountNeverPassesTheMaximum(t *testing.T) {
	big1 := new(big.Int)
	random := rand.New(rand.NewSource(3))
	limit := big.NewInt(maxCount)
	values := []int{0, 1, 2, maxCount - 1, maxCount, maxCount / 2, maxCount/2 + 1}
	for n := 0; n < 5000; n++ {
		values = append(values, random.Intn(maxCount))
	}
	for i := 0; i < len(values); i++ {
		for j := 0; j < len(values) && j < 200; j++ {
			a, b := values[i], values[(i+j)%len(values)]
			want := big1.Add(big.NewInt(int64(a)), big.NewInt(int64(b)))
			if want.Cmp(limit) > 0 {
				want = limit
			}
			if got := addCount(a, b); int64(got) != want.Int64() || got < 0 {
				t.Fatalf("addCount(%d, %d) = %d, want %s", a, b, got, want)
			}
		}
	}
}

func TestReadCounters(t *testing.T) {
	cases := []struct {
		name string
		text string
		want []Counter
		ok   bool
	}{
		{"no peers", "", nil, true},
		{"one peer", "KA\t100\t200\n", []Counter{{"KA", 200, 100}}, true},
		{"two peers", "KA\t1\t2\nKB\t3\t4\n", []Counter{{"KA", 2, 1}, {"KB", 4, 3}}, true},
		{"18 digits", "KA\t999999999999999999\t0\n", []Counter{{"KA", 0, maxCount}}, true},
		{"19 digits", "KA\t1000000000000000000\t0\n", nil, false},
		{"no digits", "KA\t\t0\n", nil, false},
		{"sign", "KA\t-1\t0\n", nil, false},
		{"hex", "KA\t0x1\t0\n", nil, false},
		{"no final newline", "KA\t1\t2", nil, false},
		{"missing field", "KA\t1\n", nil, false},
		{"extra field", "KA\t1\t2\t3\n", nil, false},
		{"blank line", "KA\t1\t2\n\n", nil, false},
		{"tab in the key", "K\tA\t1\t2\n", nil, false},
		{"one bad line among good ones", "KA\t1\t2\nKB\tx\t4\n", nil, false},
		{"empty key", "\t1\t2\n", []Counter{{"", 2, 1}}, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			m := installFakeMachine(t)
			m.transfers = []string{c.text}
			got, ok := readCounters()
			if ok != c.ok || len(got) != len(c.want) {
				t.Fatalf("got %v, %v", got, ok)
			}
			for i := range got {
				if got[i] != c.want[i] {
					t.Errorf("counter %d is %v, want %v", i, got[i], c.want[i])
				}
			}
			if !ok && c.text != "" && len(m.logs) != 1 {
				t.Errorf("logs %v", m.logs)
			}
		})
	}
}

func TestReadCountersFailsWhenWgFails(t *testing.T) {
	installFakeMachine(t)
	if _, ok := readCounters(); ok {
		t.Error("readCounters succeeded without a transfer")
	}
}

// trafficRun runs LogTraffic against transfers, one text for the baseline and one for each minute.
func trafficRun(t *testing.T, names string, hours []string, transfers ...string) (*fakeMachine, bool) {
	t.Helper()
	m := installFakeMachine(t)
	m.transfers = transfers
	m.hours = hours
	m.minutes = len(transfers) - 1
	m.files[peerNamesPath] = names
	return m, LogTraffic()
}

func TestLogTrafficTotalsTheHoursSamples(t *testing.T) {
	m, stopped := trafficRun(t, `{"KA":"alice"}`, []string{"H1"}, "KA\t100\t200\n", "KA\t150\t260\n", "KA\t10\t20\n")
	// The second sample is below the first, so the counters started again and its whole value counts.
	want := []string{"H1 alice sent=80 received=60"}
	if !stopped || len(m.logs) != 1 || m.logs[0] != want[0] {
		t.Errorf("stopped %v, logs %q, want %q", stopped, m.logs, want)
	}
}

func TestLogTrafficLogsAHourWhenItEnds(t *testing.T) {
	m, stopped := trafficRun(t, `{"KA":"alice"}`, []string{"H1", "H1", "H2", "H2"}, "KA\t0\t0\n", "KA\t5\t7\n", "KA\t6\t9\n", "KA\t6\t9\n")
	want := []string{"H1 alice sent=9 received=6"}
	if !stopped || len(m.logs) != 1 || m.logs[0] != want[0] {
		t.Errorf("stopped %v, logs %q, want %q", stopped, m.logs, want)
	}
}

func TestLogTrafficTwoHoursEachLogTheirOwnTotals(t *testing.T) {
	m, _ := trafficRun(t, `{"KA":"alice"}`, []string{"H1", "H2", "H2", "H2"}, "KA\t0\t0\n", "KA\t5\t7\n", "KA\t9\t10\n", "KA\t9\t10\n")
	want := []string{"H1 alice sent=7 received=5", "H2 alice sent=3 received=4"}
	if len(m.logs) != 2 || m.logs[0] != want[0] || m.logs[1] != want[1] {
		t.Errorf("logs %q, want %q", m.logs, want)
	}
}

func TestLogTrafficNamesAndIdlePeers(t *testing.T) {
	m, _ := trafficRun(t, `{"KA":"alice","KC":7}`, []string{"H1"},
		"KA\t0\t0\nKB\t0\t0\nKC\t0\t0\nKD\t4\t4\n",
		"KA\t1\t2\nKB\t3\t4\nKC\t5\t6\nKD\t4\t4\nKE\t8\t9\n")
	// KD stays unchanged and logs nothing. KB has no name and KC's name is no string, so both log under their keys. KE is new and starts from zero.
	want := []string{"H1 alice sent=2 received=1", "H1 KB sent=4 received=3", "H1 KC sent=6 received=5", "H1 KE sent=9 received=8"}
	if len(m.logs) != len(want) {
		t.Fatalf("logs %q, want %q", m.logs, want)
	}
	for i := range want {
		if m.logs[i] != want[i] {
			t.Errorf("line %d is %q, want %q", i, m.logs[i], want[i])
		}
	}
}

func TestLogTrafficPeersWithOneNameShareATotal(t *testing.T) {
	m, _ := trafficRun(t, `{"KA":"laptop","KB":"laptop"}`, []string{"H1"}, "KA\t0\t0\nKB\t0\t0\n", "KA\t1\t2\nKB\t10\t20\n")
	if len(m.logs) != 1 || m.logs[0] != "H1 laptop sent=22 received=11" {
		t.Errorf("logs %q", m.logs)
	}
}

func TestLogTrafficTotalStaysAtTheMaximum(t *testing.T) {
	m, _ := trafficRun(t, `{"K":"big"}`, []string{"H1"}, "K\t0\t0\n", "K\t999999999999999999\t0\n", "K\t5\t0\n", "K\t999999999999999999\t0\n")
	if len(m.logs) != 1 || m.logs[0] != "H1 big sent=0 received="+strconv.Itoa(maxCount) {
		t.Errorf("logs %q", m.logs)
	}
}

func TestLogTrafficReturnsFalseAtAFailedSample(t *testing.T) {
	cases := []struct {
		name  string
		names string
		files bool
		logs  int
	}{
		{"peer names are no object", `[`, true, 1},
		{"peer names are missing", "", false, 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			m := installFakeMachine(t)
			m.transfers = []string{"K\t0\t0\n", "K\t1\t1\n"}
			m.hours = []string{"H1"}
			m.minutes = 5
			if c.files {
				m.files[peerNamesPath] = c.names
			}
			if LogTraffic() {
				t.Error("LogTraffic reported a stop")
			}
			if len(m.logs) != c.logs {
				t.Errorf("logs %q", m.logs)
			}
		})
	}
	m := installFakeMachine(t)
	m.transfers = []string{"K\t0\t0\n", "K\t1\t1\n", "garbage"}
	m.hours = []string{"H1"}
	m.minutes = 5
	m.files[peerNamesPath] = `{"K":"alice"}`
	if LogTraffic() {
		t.Error("LogTraffic reported a stop after a bad sample")
	}
	if len(m.logs) != 2 || m.logs[1] != "H1 alice sent=1 received=1" {
		t.Errorf("a failed sample must log the hour's totals so far, logs %q", m.logs)
	}
}

func TestLogTrafficFailedBaselineLogsOneLine(t *testing.T) {
	m, stopped := trafficRun(t, `{}`, []string{"H1"}, "garbage")
	if stopped || len(m.logs) != 1 || !strings.Contains(m.logs[0], "no peer's counters") {
		t.Errorf("stopped %v, logs %q", stopped, m.logs)
	}
}
