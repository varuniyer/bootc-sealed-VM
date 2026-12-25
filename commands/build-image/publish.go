package main

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"commands/uefivars"
)

// publish uploads the release's files to its own directory and then moves latest, so latest names only files that
// the bucket holds. The release bucket refuses to replace a release's object, and the test bucket takes the files
// of a candidate again after a failed test.
func (b *build) publish(bucket string, release int) error {
	var onlyNew []string
	if bucket == b.releaseBucket {
		onlyNew = []string{"--if-none-match", "*"}
	}
	for _, file := range []string{"image", "kernel", "signed-pcr-policy"} {
		if err := run(append([]string{"aws", "s3api", "put-object", "--bucket", bucket, "--key", "releases/" + strconv.Itoa(release) + "/" + file,
			"--body", releaseDirectory + "/" + file}, onlyNew...)...); err != nil {
			return err
		}
	}
	return run("aws", "s3api", "put-object", "--bucket", bucket, "--key", "latest", "--body", releaseDirectory+"/latest")
}

// removeAMI deregisters the AMI of that name, if one exists, and deletes its snapshot.
func removeAMI(name string) error {
	image, err := capture("aws", "ec2", "describe-images", "--owners", "self", "--filters", "Name=name,Values="+name, "--query", "Images[].[ImageId,BlockDeviceMappings[0].Ebs.SnapshotId]", "--output", "text")
	if err != nil {
		return err
	}
	fields := strings.Fields(image)
	if len(fields) != 2 {
		return nil
	}
	if err := run("aws", "ec2", "deregister-image", "--image-id", fields[0]); err != nil {
		return err
	}
	return run("aws", "ec2", "delete-snapshot", "--snapshot-id", fields[1])
}

// registerAMI registers the snapshot of a release's first disk as an AMI and returns its ID. The Secure Boot
// certificate is the firmware's platform key, key exchange key, and signature database.
func (b *build) registerAMI(name, snapshot string, release int) (string, error) {
	certificate, err := secureBootCertificate()
	if err != nil {
		return "", err
	}
	// The build's role registers only an AMI whose Name tag is VM_AMI_NAME, the release test's candidate included.
	// The GUID names the owner of the firmware's Secure Boot entries, and a fixed one keeps PCR 7 the same for every VM.
	return capture("aws", "ec2", "register-image",
		"--name", name,
		"--architecture", "arm64",
		"--boot-mode", "uefi",
		"--tpm-support", "v2.0",
		"--ena-support",
		"--virtualization-type", "hvm",
		"--root-device-name", "/dev/sda1",
		"--block-device-mappings", "DeviceName=/dev/sda1,Ebs={SnapshotId="+snapshot+",VolumeType=gp3}",
		"--tag-specifications", "ResourceType=image,Tags=[{Key=Name,Value="+b.settings["VM_AMI_NAME"]+"},{Key="+releaseTag+",Value="+strconv.Itoa(release)+"}]",
		"--uefi-data", uefivars.Encode(certificate, "6e0c3a2a-58c5-4b0b-9d2f-7b7a3c1f4e11", time.Now()),
		"--query", "ImageId", "--output", "text")
}

// publishReleaseOfBuild writes what the release holds to inputsFile and publishes a GitHub release under the token
// that set-github-token stores.
func (b *build) publishReleaseOfBuild() error {
	tailscaleVersion, err := capture("podman", "run", "--rm", "--network=none", stageImage("rootfs"), "tailscale", "version")
	if err != nil {
		return err
	}
	var inputs strings.Builder
	for _, dependency := range [][2]string{{goName, b.goVersion}, {caddyName, b.caddyTag}, {tailscaleName, strings.SplitN(tailscaleVersion, "\n", 2)[0]},
		{linuxName, b.newest.kernel}, {llvmName, b.newest.llvm}, {refpolicyName, b.newest.refpolicy}, {selinuxName, b.newest.selinux}} {
		inputs.WriteString(dependencyLine + " " + dependency[0] + " " + dependency[1] + "\n")
	}
	if err := os.WriteFile(inputsFile, []byte(inputs.String()), 0o644); err != nil {
		return err
	}
	token, err := capture("aws", "ssm", "get-parameters", "--names", b.settings["BUILD_PARAMETER_PATH"]+b.settings["GITHUB_TOKEN_PARAMETER"], "--with-decryption", "--query", "Parameters[].Value", "--output", "text")
	if err != nil {
		return err
	}
	// The query prints nothing where Parameter Store holds no token.
	fields := strings.Fields(token)
	if len(fields) == 0 {
		fmt.Println("Parameter Store holds no GitHub token, so the build publishes no release.")
		return nil
	}
	return publishGitHubRelease(fields[0], b.settings["GITHUB_REPOSITORY"], append([]string{".", "/root/website"}, projectClones()...))
}
