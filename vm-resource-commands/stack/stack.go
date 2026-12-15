// Package stack deploys infrastructure.yaml through a CloudFormation change set, as the AWS CLI's
// cloudformation deploy does, and reads the stack's parameters and outputs.
package stack

import (
	"slices"
	"strconv"
	"strings"
	"vm-resources/machine"
	"vm-resources/text"
)

// sortedByKey returns pairs in the order of their keys' bytes, keeping the order of equal keys, and
// leaves pairs unchanged.
func sortedByKey(pairs []machine.KeyValue) []machine.KeyValue {
	sorted := slices.Clone(pairs)
	slices.SortStableFunc(sorted, func(a, b machine.KeyValue) int { return strings.Compare(a.Key, b.Key) })
	return sorted
}

// Name is the stack that infrastructure.yaml defines.
const Name = "bootc"

// Present reports whether CloudFormation holds the stack, in any status.
func Present() (bool, string) {
	_, found, failure := machine.DescribeStack(Name)
	return found, failure
}

// FetchParameterPairs returns the stack's parameters in the order of their keys.
func FetchParameterPairs() ([]machine.KeyValue, string) {
	described, found, failure := machine.DescribeStack(Name)
	if failure != "" {
		return nil, failure
	}
	if !found {
		return nil, "CloudFormation holds no " + Name + " stack"
	}
	return sortedByKey(described.Parameters), ""
}

// FetchOutputValue returns the value of key in the stack's outputs.
func FetchOutputValue(key string) (string, string) {
	described, found, failure := machine.DescribeStack(Name)
	if failure != "" {
		return "", failure
	}
	if found {
		for _, output := range described.Outputs {
			if output.Key == key {
				return output.Value, ""
			}
		}
	}
	return "", "the " + Name + " stack has no output " + key
}

// DeployTemplate creates or updates the stack from template with parameters and waits for the
// change to finish. It changes nothing while a complete stack holds both already, and it deletes a
// change set that holds no change and succeeds once that deletion does.
func DeployTemplate(template string, parameters []machine.KeyValue) string {
	described, found, failure := machine.DescribeStack(Name)
	if failure != "" {
		return failure
	}
	// A change that a stopped run started ends first. A stack whose creation rolled back holds no
	// resource and takes no change set, so DeployTemplate deletes it and creates it again.
	for found && strings.HasSuffix(described.Status, "_IN_PROGRESS") && described.Status != "REVIEW_IN_PROGRESS" {
		if !machine.Pause(text.PollSeconds, false) {
			return text.Interrupted
		}
		described, found, failure = machine.DescribeStack(Name)
		if failure != "" {
			return failure
		}
	}
	if found && described.Status == "ROLLBACK_COMPLETE" {
		failure = Remove()
		if failure != "" {
			return failure
		}
		found = false
	}
	sorted := sortedByKey(parameters)
	if found && strings.HasSuffix(described.Status, "_COMPLETE") {
		original, failure := machine.GetOriginalTemplate(Name)
		if failure != "" {
			return failure
		}
		if original == template && slices.Equal(sortedByKey(described.Parameters), sorted) {
			return ""
		}
	}
	// A stack whose first change set never ran stays in REVIEW_IN_PROGRESS and takes a CREATE change
	// set again.
	operation := "UPDATE"
	if !found || described.Status == "REVIEW_IN_PROGRESS" {
		operation = "CREATE"
	}
	id, failure := machine.CreateChangeSet(Name, "vm-resources-"+strconv.Itoa(machine.Now()), operation, template, sorted)
	if failure != "" {
		return failure
	}
	for {
		status, reason, failure := machine.DescribeChangeSet(id)
		if failure != "" {
			return failure
		}
		if status == "CREATE_COMPLETE" {
			break
		}
		if status == "FAILED" {
			if strings.Contains(reason, "didn't contain changes") || strings.Contains(reason, "No updates are to be performed") {
				return machine.DeleteChangeSet(id)
			}
			return "the change set of the " + Name + " stack failed: " + reason
		}
		if !machine.Pause(text.PollSeconds, false) {
			return text.Interrupted
		}
	}
	failure = machine.ExecuteChangeSet(id)
	if failure != "" {
		return failure
	}
	return waitForStatus([]string{"CREATE_COMPLETE", "UPDATE_COMPLETE"})
}

// Remove deletes the stack and waits until CloudFormation holds it no more. It changes nothing
// while the stack is missing.
func Remove() string {
	_, found, failure := machine.DescribeStack(Name)
	if failure != "" || !found {
		return failure
	}
	failure = machine.DeleteStack(Name)
	if failure != "" {
		return failure
	}
	return waitForStatus([]string{"DELETE_COMPLETE"})
}

// waitForStatus waits until the stack reaches a status in done, or is gone when done holds
// DELETE_COMPLETE, and fails on any other status that ends an operation.
func waitForStatus(done []string) string {
	for {
		described, found, failure := machine.DescribeStack(Name)
		if failure != "" {
			return failure
		}
		if slices.Contains(done, described.Status) || (!found && slices.Contains(done, "DELETE_COMPLETE")) {
			return ""
		}
		if !found || !strings.HasSuffix(described.Status, "_IN_PROGRESS") {
			return "the " + Name + " stack ended in " + described.Status + ": " + described.StatusReason
		}
		if !machine.Pause(text.PollSeconds, false) {
			return text.Interrupted
		}
	}
}
