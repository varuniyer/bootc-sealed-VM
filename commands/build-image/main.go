// Command build-image runs as root on a build instance, from the repository's clone (see infrastructure.yaml). It
// builds a release of the VM's image, publishes it to the release bucket, and replaces the VM AMI.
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
	"commands/versionlist"
)

// These are the directories and the tree configuration's files that more than one step names, all under the working
// directory.
const (
	projectSourcesDirectory = "project-sources"
	kernelTreeDirectory     = "kernel-tree"
	kernelModulesDirectory  = "kernel-modules"
	treeConfiguration       = "erofs-verity-image"
	imagePublicKeyFile      = treeConfiguration + "/image.pub"
	pcrPublicKeyFile        = treeConfiguration + "/pcr.pub"
)

// build holds what the steps of one build share.
type build struct {
	settings                             map[string]string
	releaseBucket, rpmBucket, logBucket  string
	releaseTestBucket                    string
	buildRun, instanceID                 string
	goVersion, caddyTag, websiteVersions string
	newest                               versions
}

// key returns the KMS key alias of the setting.
func (b *build) key(setting string) string { return b.settings[setting] }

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
	for _, clone := range append([]string{"."}, projectClones()...) {
		commit, err := headCommit(clone)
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

// writeTreeConfiguration writes the files that the verity-protected image holds in /etc/erofs-verity-image: the
// public halves of the image and PCR keys, the release bucket's name, and the bucket that the release test's VM
// reads in its place.
func (b *build) writeTreeConfiguration() error {
	if err := os.Mkdir(treeConfiguration, 0o755); err != nil {
		return err
	}
	for file, key := range map[string]string{imagePublicKeyFile: "IMAGE_KEY", pcrPublicKeyFile: "PCR_KEY"} {
		if err := writePublicKey(b.key(key), file); err != nil {
			return err
		}
	}
	return os.WriteFile(treeConfiguration+"/config.json", []byte(`{"bucket":"`+b.releaseBucket+`","role_buckets":{"`+commands.ReleaseTestName+`":"`+b.releaseTestBucket+`"}}`+"\n"), 0o644)
}

// projectClones returns each project's clone. Glob fails only for a malformed pattern.
func projectClones() []string {
	clones, _ := filepath.Glob(projectSourcesDirectory + "/*")
	return clones
}

func headCommit(clone string) (string, error) {
	return capture("git", "-C", clone, "rev-parse", "HEAD")
}

func (b *build) buildAndPublish() error {
	if err := run("cp", "-r", "/root/website", "/root/"+projectSourcesDirectory, "."); err != nil {
		return err
	}
	if err := b.writeTreeConfiguration(); err != nil {
		return err
	}
	if err := b.pullBuilder(); err != nil {
		return err
	}
	var err error
	if b.newest, err = upstreamVersions(); err != nil {
		return err
	}
	rpmCache, err := b.openCache()
	if err != nil {
		return err
	}
	if err := b.buildKernel(rpmCache); err != nil {
		return err
	}
	if err := b.compilePrograms(rpmCache); err != nil {
		return err
	}
	if err := run("cp", "-a", kernelTreeDirectory+"/installed/usr/lib/modules", kernelModulesDirectory); err != nil {
		return err
	}
	// The rootfs stage takes the site from the build context.
	if err := run("podman", "build", "--layers=false", "--pull=never", "-f", "Containerfile", "--target", "site", "-o", "site", "."); err != nil {
		return err
	}
	// The website's tools are listed for the release notes, apart from the files that the image serves.
	versionsFile := filepath.Join("site", versionlist.WebsiteFile)
	websiteVersions, err := os.ReadFile(versionsFile)
	if err != nil {
		return err
	}
	b.websiteVersions = string(websiteVersions)
	if err := os.Remove(versionsFile); err != nil {
		return err
	}
	for _, target := range []string{"vm-resources-compile", "rootfs", "kernel-toolchain"} {
		if err := stage(target, append(b.llvmArguments(), "--build-arg", "refpolicy_version="+b.newest.refpolicy, "--build-arg", "selinux_version="+b.newest.selinux)...); err != nil {
			return err
		}
	}
	// The release tools read the rootfs stage's tree on the instance.
	mountPoint, err := capture("podman", "image", "mount", stageImage("rootfs"))
	if err != nil {
		return err
	}
	if err := os.Symlink(strings.TrimSpace(mountPoint), rootfsTree); err != nil {
		return err
	}
	if err := b.waitForVerdict(); err != nil {
		return err
	}
	release, err := b.nextRelease()
	if err != nil {
		return err
	}
	if err := b.makeRelease(release); err != nil {
		return err
	}
	vmAMIName := b.settings["VM_AMI_NAME"]
	volume, err := capture("aws", "ec2", "describe-volumes", "--filters", "Name=attachment.instance-id,Values="+b.instanceID, "Name=attachment.device,Values=/dev/sdf", "--query", "Volumes[0].VolumeId", "--output", "text")
	if err != nil {
		return err
	}
	if err := releaseTool("disk", "-image", releaseDirectory+"/image",
		"-kernel", releaseDirectory+"/kernel", "-signed-pcr-policy", releaseDirectory+"/signed-pcr-policy",
		// The sizes are in MiB, and the command requires both.
		"-esp-mebibytes", "1024", "-slot-mebibytes", "4096", "-output",
		"/dev/disk/by-id/nvme-Amazon_Elastic_Block_Store_"+strings.Replace(volume, "-", "", 1)); err != nil {
		return err
	}
	if err := run("sync"); err != nil {
		return err
	}
	snapshot, err := capture("aws", "ec2", "create-snapshot",
		"--volume-id", volume,
		"--description", vmAMIName,
		"--tag-specifications", "ResourceType=snapshot,Tags=[{Key=Name,Value="+vmAMIName+"}]",
		"--query", "SnapshotId", "--output", "text")
	if err != nil {
		return err
	}
	// The waiter gives up after ten minutes, and a first snapshot of the volume can take longer.
	wait := []string{"aws", "ec2", "wait", "snapshot-completed", "--snapshot-ids", snapshot}
	if err := run(wait...); err != nil {
		if err := run(wait...); err != nil {
			return err
		}
	}
	err = b.testRelease(vmAMIName, release, snapshot)
	if err == nil {
		err = b.publish(b.releaseBucket, release)
	}
	if err != nil {
		return errors.Join(err, run("aws", "ec2", "delete-snapshot", "--snapshot-id", snapshot))
	}
	if err := removeAMI(vmAMIName); err != nil {
		return err
	}
	if _, err := b.registerAMI(vmAMIName, snapshot, release); err != nil {
		return err
	}
	return b.publishReleaseOfBuild()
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
	b := &build{settings: settings, goVersion: strings.TrimSpace(string(goVersion)), releaseBucket: os.Getenv("RELEASE_BUCKET"),
		rpmBucket: os.Getenv("RPM_BUCKET"), logBucket: os.Getenv("BUILD_LOG_BUCKET"), releaseTestBucket: os.Getenv("RELEASE_TEST_BUCKET")}
	if b.releaseBucket == "" || b.rpmBucket == "" || b.logBucket == "" || b.releaseTestBucket == "" {
		return nil, errors.New("RELEASE_BUCKET, RPM_BUCKET, BUILD_LOG_BUCKET, or RELEASE_TEST_BUCKET is unset")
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
		err = b.buildAndPublish()
	}
	if err != nil {
		os.Stderr.WriteString("build-image: " + err.Error() + "\n")
		os.Exit(1)
	}
}
