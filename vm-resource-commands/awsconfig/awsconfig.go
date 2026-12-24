// Package awsconfig loads the AWS SDK configuration that every command shares.
package awsconfig

import (
	"vm-resources/machine"
	"vm-resources/settings"
)

// Configure returns settings.json's REGION, where the deployment's AWS resources live, and loads
// this machine's AWS sign-in for it.
func Configure() (string, string) {
	deploymentSettings, failure := settings.Load("settings.json")
	if failure != "" {
		return "", failure
	}
	return deploymentSettings.Region, machine.LoadAWS(deploymentSettings.Region)
}
