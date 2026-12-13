// Package awsconfig loads the AWS SDK configuration that every command shares.
package awsconfig

import (
	"commands"
	"vm-resources/machine"
)

// Configure loads this machine's AWS sign-in for the region of the registry whose images
// containers/policy.json makes the VM accept, which holds every AWS resource, and returns the
// region. It fails while this machine has no AWS sign-in.
func Configure() (string, string) {
	policy, ok := machine.ReadFile("containers/policy.json")
	if !ok {
		return "", "containers/policy.json cannot be read"
	}
	start, ok := commands.DocumentStart(policy)
	if !ok {
		return "", "containers/policy.json: the text is no JSON value"
	}
	policyEntries, ok := commands.ObjectEntries(policy, start)
	if !ok {
		return "", "containers/policy.json holds no object"
	}
	// A missing or null transports or docker member names no registry.
	var registries []commands.Entry
	transports, hasTransports := commands.EntryStart(policyEntries, "transports")
	if hasTransports {
		transportEntries, transportsOK := commands.ObjectEntries(policy, transports)
		if !transportsOK {
			return "", "containers/policy.json: transports is no object"
		}
		docker, hasDocker := commands.EntryStart(transportEntries, "docker")
		if hasDocker {
			dockerEntries, dockerOK := commands.ObjectEntries(policy, docker)
			if !dockerOK {
				return "", "containers/policy.json: transports.docker is no object"
			}
			registries = dockerEntries
		}
	}
	if len(registries) == 0 {
		return "", "containers/policy.json names no registry"
	}
	registry := registries[0].Key
	for i := 1; i < len(registries); i++ {
		if registries[i].Key < registry {
			registry = registries[i].Key
		}
	}
	// The region is the first run of bytes other than '.' that lies between ".ecr." and a '.'.
	for i := 0; i+5 <= len(registry); i++ {
		if registry[i:i+5] == ".ecr." {
			end := i + 5
			for end < len(registry) && registry[end] != '.' {
				end++
			}
			if end > i+5 && end < len(registry) {
				region := registry[i+5 : end]
				return region, machine.LoadAWS(region)
			}
		}
	}
	return "", "containers/policy.json's registry " + registry + " names no ECR region"
}
