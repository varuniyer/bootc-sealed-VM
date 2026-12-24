// Command build-image runs as root on a build instance, from the repository's clone. It ends every older build,
// imports the builder, and waits for the verdict of the run's test instance.
package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"commands"
	"commands/sources"
)

// build holds what the steps of one build share.
type build struct {
	settings                 map[string]string
	logBucket, builderBucket string
	buildRun, instanceID     string
	goVersion                string
}

// terminateOlderBuilds ends every older build, whose release would otherwise follow this one's. EC2 reports launch
// times to the second, so the instance ID orders builds launched in the same second.
func (b *build) terminateOlderBuilds() error {
	launched, err := capture("aws", "ec2", "describe-instances", "--instance-ids", b.instanceID, "--query", "Reservations[0].Instances[0].LaunchTime", "--output", "text")
	if err != nil {
		return err
	}
	older, err := capture("aws", "ec2", "describe-instances", "--filters", "Name=tag:Name,Values="+b.settings["BUILD_INSTANCE_NAME"], "Name=instance-state-name,Values=pending,running",
		"--query", fmt.Sprintf("Reservations[].Instances[?LaunchTime < '%[1]s' || LaunchTime == '%[1]s' && InstanceId < '%[2]s'][].InstanceId", launched, b.instanceID), "--output", "text")
	if err != nil || older == "" {
		return err
	}
	return run(append([]string{"aws", "ec2", "terminate-instances", "--instance-ids"}, strings.Fields(older)...)...)
}

// waitForVerdict waits for the run's test instance to record its verdict, and fails unless it passed the checks of
// the sources that this build holds.
func (b *build) waitForVerdict() error {
	var commits []string
	// Glob fails only for a malformed pattern.
	clones, _ := filepath.Glob("project-sources/*")
	for _, clone := range append([]string{"."}, clones...) {
		commit, err := capture("git", "-C", clone, "rev-parse", "HEAD")
		if err != nil {
			return err
		}
		commits = append(commits, commit)
	}
	testedHash := sources.Hash(b.goVersion, commits)
	prefix := "test-verdicts/" + b.buildRun + "/"
	// The AWS CLI prints None for a text query that matches nothing.
	const noObjects = "None"
	keys := noObjects
	var err error
	for minute := 0; minute < 150 && keys == noObjects; minute++ {
		if minute > 0 {
			pause(time.Minute)
		}
		if keys, err = capture("aws", "s3api", "list-objects-v2", "--bucket", b.logBucket, "--prefix", prefix, "--query", "Contents[].Key", "--output", "text"); err != nil {
			return err
		}
	}
	if keys != prefix+testedHash+"-passed" {
		return fmt.Errorf("no passed test verdict covers the sources %s: %s", testedHash, keys)
	}
	return nil
}

func newBuild() (*build, error) {
	text, err := os.ReadFile("settings.json")
	if err != nil {
		return nil, err
	}
	settings, ok := commands.Settings(string(text))
	if !ok {
		return nil, errors.New("settings.json holds a value that is no string, integer, or array of strings")
	}
	goVersion, err := os.ReadFile("go-version")
	if err != nil {
		return nil, err
	}
	b := &build{settings: settings, goVersion: strings.TrimSpace(string(goVersion)),
		logBucket:     os.Getenv("BUILD_LOG_BUCKET"),
		builderBucket: os.Getenv("BUILDER_BUCKET")}
	if b.logBucket == "" || b.builderBucket == "" {
		return nil, errors.New("BUILD_LOG_BUCKET or BUILDER_BUCKET is unset")
	}
	fetchMetadata, ok := instanceMetadata()
	if !ok {
		return nil, errors.New("IMDS gave no session token")
	}
	for path, value := range map[string]*string{"tags/instance/BuildRun": &b.buildRun, "instance-id": &b.instanceID} {
		if *value, ok = fetchMetadata(path); !ok {
			return nil, fmt.Errorf("IMDS holds no %s", path)
		}
	}
	region, ok := fetchMetadata("placement/region")
	if !ok {
		return nil, errors.New("IMDS holds no region")
	}
	return b, os.Setenv("AWS_DEFAULT_REGION", region)
}

func main() {
	err := run("dnf", "install", "-y", "-q", "podman")
	var b *build
	if err == nil {
		b, err = newBuild()
	}
	if err == nil {
		err = b.terminateOlderBuilds()
	}
	if err == nil {
		err = b.importBuilder()
	}
	if err == nil {
		err = b.waitForVerdict()
	}
	if err != nil {
		os.Stderr.WriteString("build-image: " + err.Error() + "\n")
		os.Exit(1)
	}
}
