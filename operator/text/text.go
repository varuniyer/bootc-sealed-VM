// Package text holds the failure and wait constants that the vm-resources commands share, and the
// join of two failure texts.
package text

// Interrupted is the failure of a wait that a signal ends, in the words of a canceled context.
const Interrupted = "context canceled"

// PollSeconds is the wait between two polls of a resource that AWS changes.
const PollSeconds = 10

// JoinFailures returns both failure texts on two lines, or the one that is not empty.
func JoinFailures(first string, second string) string {
	if first == "" {
		return second
	}
	if second == "" {
		return first
	}
	return first + "\n" + second
}
