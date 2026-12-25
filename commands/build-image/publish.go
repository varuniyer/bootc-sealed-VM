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

// replaceAMI writes the release's first disk to the instance's second volume, whose snapshot becomes the VM AMI,
// with the Secure Boot certificate as the firmware's platform key, key exchange key, and signature database.
func (b *build) replaceAMI(release int) error {
	name := b.settings["VM_AMI_NAME"]
	volume, err := capture("aws", "ec2", "describe-volumes", "--filters", "Name=attachment.instance-id,Values="+b.instanceID, "Name=attachment.device,Values=/dev/sdf", "--query", "Volumes[0].VolumeId", "--output", "text")
	if err != nil {
		return err
	}
	if err := releaseContainer(stageImage("release-tools"), []string{"--privileged", "-v", "/dev:/dev"}, "erofs-verity-image", "disk", "-image", releaseMount+"/image",
		"-kernel", releaseMount+"/kernel", "-signed-pcr-policy", releaseMount+"/signed-pcr-policy",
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
		"--description", name,
		"--tag-specifications", "ResourceType=snapshot,Tags=[{Key=Name,Value="+name+"}]",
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
	certificate, err := secureBootCertificate()
	if err != nil {
		return err
	}
	oldImage, err := capture("aws", "ec2", "describe-images", "--owners", "self", "--filters", "Name=name,Values="+name, "--query", "Images[].[ImageId,BlockDeviceMappings[0].Ebs.SnapshotId]", "--output", "text")
	if err != nil {
		return err
	}
	if fields := strings.Fields(oldImage); len(fields) == 2 {
		if err := run("aws", "ec2", "deregister-image", "--image-id", fields[0]); err != nil {
			return err
		}
		if err := run("aws", "ec2", "delete-snapshot", "--snapshot-id", fields[1]); err != nil {
			return err
		}
	}
	// The GUID names the owner of the firmware's Secure Boot entries, and a fixed one keeps PCR 7 the same for every VM.
	return run("aws", "ec2", "register-image",
		"--name", name,
		"--architecture", "arm64",
		"--boot-mode", "uefi",
		"--tpm-support", "v2.0",
		"--ena-support",
		"--virtualization-type", "hvm",
		"--root-device-name", "/dev/sda1",
		"--block-device-mappings", "DeviceName=/dev/sda1,Ebs={SnapshotId="+snapshot+",VolumeType=gp3}",
		"--tag-specifications", "ResourceType=image,Tags=[{Key=Name,Value="+name+"},{Key="+releaseTag+",Value="+strconv.Itoa(release)+"}]",
		"--uefi-data", uefivars.Encode(certificate, "6e0c3a2a-58c5-4b0b-9d2f-7b7a3c1f4e11", time.Now()))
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
