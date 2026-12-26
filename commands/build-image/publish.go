package main

import (
	"commands/builder"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"commands/uefivars"
	"commands/versionlist"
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

const dependenciesFile = "dependencies.txt"

// publishReleaseOfBuild writes the image's dependencies to dependenciesFile and has signed-go-build publish a GitHub
// release under the token that set-github-token stores, which reaches it in its environment.
func (b *build) publishReleaseOfBuild() error {
	tailscaleVersion, err := capture("podman", "run", "--rm", "--network=none", stageImage("rootfs"), "tailscale", "version")
	if err != nil {
		return err
	}
	// ca-bundle's first line states the version of the module that holds the certificates.
	versionLine, err := capture("podman", "run", "--rm", "--network=none", "--mount", "type=image,source="+stageImage("rootfs")+",destination=/rootfs",
		builder.LocalImage, "head", "-n", "1", "/rootfs/etc/ssl/certs/ca-certificates.crt")
	if err != nil {
		return err
	}
	certificatesVersion, ok := strings.CutPrefix(strings.TrimSpace(versionLine), "x509roots/fallback ")
	if !ok {
		return errors.New("ca-certificates.crt must start with its module and version")
	}
	var dependencies strings.Builder
	for _, dependency := range [][2]string{{"Go", b.goVersion}, {"Caddy", b.caddyTag}, {"Tailscale", strings.SplitN(tailscaleVersion, "\n", 2)[0]},
		{"Linux", b.newest.kernel}, {"refpolicy", b.newest.refpolicy}, {"SELinux", b.newest.selinux}, {"CA-certificates", certificatesVersion}} {
		dependencies.WriteString("dependency " + dependency[0] + " " + dependency[1] + "\n")
	}
	builderVersions, err := capture("podman", "run", "--rm", "--network=none", builder.LocalImage, "cat", versionlist.BuilderFile)
	if err != nil {
		return err
	}
	dependencies.WriteString(versionlist.Line(versionlist.BuilderKeyword, "LLVM", b.newest.llvm) + strings.TrimSpace(builderVersions) + "\n" + b.websiteVersions)
	if err := os.WriteFile(dependenciesFile, []byte(dependencies.String()), 0o644); err != nil {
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
	if err := os.Setenv("GITHUB_TOKEN", fields[0]); err != nil {
		return err
	}
	defer os.Unsetenv("GITHUB_TOKEN")
	return run(append([]string{"signed-go-build", "release", "-github", b.settings["GITHUB_REPOSITORY"], "-dependencies", dependenciesFile,
		".", "/root/website"}, projectClones()...)...)
}
