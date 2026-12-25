package main

import (
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"commands"
	"commands/passwordhash"
)

const (
	// releaseTestClient is the container that joins the test tailnet, through whose HTTP proxy the checks connect.
	releaseTestClient = "release-test-client"
	releaseTestProxy  = "localhost:1055"
	releaseTestUser   = "test"
	// releaseTag is the key of the tag that holds a release number on the VM AMI and on the release test's VM.
	releaseTag = "release"
	// downgradeRefusal is what the console of the release test's VM holds once the TPM refuses /var to an older
	// release at its release counter: PolicyNV, 0x149, answered with a policy failure, 0x126.
	downgradeRefusal = "erofs-verity-image unlock-var: the TPM answered command 0x149 with code 0x126"
	// clockSynchronized is what the console of a test VM holds once PHC-clock-sync, under confined's prefix for its
	// lines, has set the system clock within a millisecond of the PTP hardware clock.
	clockSynchronized = "confined: phc-clock-sync: synchronized to the hardware clock"
	// stagingRootsFile names the file of Let's Encrypt's staging roots, under which the test VM's certificates chain.
	stagingRootsFile = "letsencrypt/staging-roots.pem"
)

func retry(minutes int, action func() error) error {
	var err error
	for attempt := range minutes * 6 {
		if attempt > 0 {
			pause(10 * time.Second)
		}
		if err = action(); err == nil {
			return nil
		}
	}
	return err
}

// awaitConsole waits until the console output of the instance holds the line.
func awaitConsole(instanceID, line string) error {
	return retry(20, func() error {
		console, err := capture("aws", "ec2", "get-console-output", "--latest", "--instance-id", instanceID, "--query", "Output", "--output", "text")
		if err != nil {
			return err
		}
		if !strings.Contains(console, line) {
			return fmt.Errorf("the test VM's console has yet to hold %q", line)
		}
		return nil
	})
}

func captureRows(commandLine ...string) ([][]string, error) {
	output, err := capture(commandLine...)
	var rows [][]string
	for line := range strings.Lines(output) {
		rows = append(rows, strings.Fields(line))
	}
	return rows, err
}

// testRelease boots the candidate's snapshot on a new test VM, writes data, and checks the services and data. Where the
// published release can run the test, it repeats this on that release's VM, updates it to the candidate, checks again,
// and runs the downgrade test. Only a VM that a passed update test stopped is used again.
func (b *build) testRelease(vmAMIName string, release int, snapshot string) (failure error) {
	published, err := captureRows("aws", "ec2", "describe-images", "--owners", "self", "--filters", "Name=name,Values="+vmAMIName,
		"--query", "Images[].[ImageId,Tags[?Key=='"+releaseTag+"'].Value|[0]]", "--output", "text")
	if err != nil {
		return err
	}
	// The release tag marks a published release that can run the test.
	var publishedImage, publishedRelease string
	if len(published) == 1 && len(published[0]) == 2 && published[0][1] != "None" {
		publishedImage, publishedRelease = published[0][0], published[0][1]
	}
	fetchAuthKey := func(setting string) (string, error) {
		return capture("aws", "ssm", "get-parameters", "--names", b.settings["BUILD_PARAMETER_PATH"]+b.settings[setting],
			"--with-decryption", "--query", "Parameters[].Value", "--output", "text")
	}
	// Tailscale removes an ephemeral node that stays offline (https://tailscale.com/kb/1111/ephemeral-nodes), so the
	// update VM, which keeps its node while stopped, takes the non-ephemeral auth key.
	authKey, err := fetchAuthKey("RELEASE_TEST_TAILSCALE_KEY_PARAMETER")
	if err != nil {
		return err
	}
	ephemeralAuthKey, err := fetchAuthKey("RELEASE_TEST_EPHEMERAL_TAILSCALE_KEY_PARAMETER")
	if err != nil {
		return err
	}
	domain := b.settings["RELEASE_TEST_DOMAIN"]
	if domain == "" || authKey == "" || ephemeralAuthKey == "" {
		return errors.New("the release test needs RELEASE_TEST_DOMAIN in settings.json and the Tailscale auth keys that vm-resources set-release-test-tailscale-key and set-release-test-ephemeral-tailscale-key store")
	}

	password, token := rand.Text(), rand.Text()
	salt := make([]byte, 16)
	rand.Read(salt)
	derived, err := pbkdf2.Key(sha256.New, password, salt, passwordhash.Iterations, 32)
	if err != nil {
		return err
	}
	passwordHash := passwordhash.Format(false, salt, derived)
	secrets := map[string]string{
		"david-password-hash": passwordHash, "mail-password-hash": passwordhash.Format(true, salt, derived),
		"gologdb-admin-password-hash": passwordHash, "relay-password": rand.Text(), "desec-token": rand.Text(),
	}
	if secrets["dkim-key"], err = capture("openssl", "genpkey", "-quiet", "-algorithm", "RSA", "-pkeyopt", "rsa_keygen_bits:2048"); err != nil {
		return err
	}
	putParameter := func(key, value string) error {
		// The secrets reach the AWS CLI in a file, apart from its command line.
		request, err := json.Marshal(map[string]any{"Name": commands.ReleaseTestPath + key, "Value": value, "Type": "SecureString", "Overwrite": true})
		if err != nil {
			return err
		}
		if err := os.WriteFile("release-test-parameter", request, 0o600); err != nil {
			return err
		}
		return run("aws", "ssm", "put-parameter", "--cli-input-json", "file://release-test-parameter")
	}
	// Every boot of a test VM stores the pending secrets, and a node that has yet to join takes their auth key. So
	// each VM's auth key is put before that VM's launch or start.
	putPendingSecrets := func(nodeAuthKey string) error {
		secrets["tailscale-auth-key"] = nodeAuthKey
		var pending strings.Builder
		if err := json.NewEncoder(&pending).Encode(secrets); err != nil {
			return err
		}
		return putParameter("pending-secrets", pending.String())
	}
	for key, value := range map[string]string{
		"domain": domain, "acme-email": "release-test@" + domain, "website-alias-domains": "www." + domain, "mail-alias-domains": ",",
		"mail-user": releaseTestUser, "dkim-selector": "test", "relay-host": "relay." + domain, "relay-username": "RELEASETESTRELAYUSER",
		"mta-sts-mode": "testing", "mta-sts-max-age": "86400",
	} {
		if err := putParameter(key, value); err != nil {
			return err
		}
	}
	if err := putPendingSecrets(ephemeralAuthKey); err != nil {
		return err
	}
	// A candidate that an earlier test left would otherwise install on a test VM's first boot.
	if err := run("aws", "s3api", "delete-object", "--bucket", b.releaseTestBucket, "--key", "latest"); err != nil {
		return err
	}

	instances, err := captureRows("aws", "ec2", "describe-instances", "--filters", "Name=tag:Name,Values="+commands.ReleaseTestName,
		"Name=instance-state-name,Values=pending,running,stopping,stopped",
		"--query", "Reservations[].Instances[].[InstanceId,State.Name,Tags[?Key=='"+releaseTag+"'].Value|[0]]", "--output", "text")
	if err != nil {
		return err
	}
	// Every other test VM is terminated, so one VM at a time serves the tailnet's Services.
	var updateVM string
	var stale []string
	for _, instance := range instances {
		if len(instance) != 3 {
			return fmt.Errorf("describe-instances answered %q", instance)
		}
		if updateVM == "" && strings.HasPrefix(instance[1], "stop") && instance[2] == publishedRelease {
			updateVM = instance[0]
			continue
		}
		stale = append(stale, instance[0])
	}
	if len(stale) > 0 {
		if err := terminate(stale...); err != nil {
			return err
		}
	}
	// The files keep the key and the password off the command lines. A node whose state is in memory is ephemeral.
	for file, content := range map[string]string{
		"release-test-key": ephemeralAuthKey, "release-test-curl": `user = "` + releaseTestUser + ":" + password + `"` + "\n",
		"release-test-token": token, "release-test-message": "Subject: " + token + "\r\n\r\n" + token + "\r\n",
	} {
		if err := os.WriteFile(file, []byte(content), 0o600); err != nil {
			return err
		}
	}
	if err := run("podman", "run", "-d", "--rm", "--network=host", "--name", releaseTestClient, "-v", "./release-test-key:/release-test-key:ro,Z",
		stageImage("rootfs"), "tailscaled", "--tun=userspace-networking", "--state=mem:", "--socket=/tmp/tailscaled.sock",
		"--outbound-http-proxy-listen="+releaseTestProxy); err != nil {
		return err
	}
	defer func() { failure = errors.Join(failure, run("podman", "rm", "--force", releaseTestClient)) }()
	client := []string{"podman", "exec", releaseTestClient, "tailscale", "--socket=/tmp/tailscaled.sock"}
	if err := retry(2, func() error {
		return run(append(client, "up", "--auth-key=file:/release-test-key", "--hostname="+releaseTestClient, "--accept-routes", "--timeout=30s")...)
	}); err != nil {
		return err
	}
	status, err := capture(append(client, "status", "--json", "--peers=false")...)
	if err != nil {
		return err
	}
	var node struct{ MagicDNSSuffix string }
	if err := json.Unmarshal([]byte(status), &node); err != nil || node.MagicDNSSuffix == "" {
		return fmt.Errorf("the client's status names no MagicDNS suffix: %q", status)
	}

	curl := []string{"curl", "--silent", "--show-error", "--fail", "--max-time", "60", "--proxy", "http://" + releaseTestProxy, "--proxytunnel", "--config", "release-test-curl", "--cacert", stagingRootsFile}
	file := "https://david." + node.MagicDNSSuffix + "/files/release-test-" + token
	solomail := "solomail." + node.MagicDNSSuffix
	mailbox := "imaps://" + solomail + "/INBOX"
	check := func(address string) error {
		content, err := capture(append(curl, file)...)
		if err != nil || content != token {
			return errors.Join(err, fmt.Errorf("DAVid returned %q", content))
		}
		found, err := capture(append(curl, mailbox, "--request", "SEARCH SUBJECT "+token)...)
		if err != nil || len(strings.Fields(strings.TrimPrefix(strings.TrimSpace(found), "* SEARCH"))) == 0 {
			return errors.Join(err, fmt.Errorf("SoloMail's search found no message: %q", found))
		}
		for _, server := range []string{solomail + ":465", "gologdb." + node.MagicDNSSuffix + ":7001"} {
			if _, err := capture("openssl", "s_client", "-brief", "-verify_return_error", "-no-CApath", "-no-CAstore", "-CAfile", stagingRootsFile,
				"-proxy", releaseTestProxy, "-connect", server,
				"-servername", strings.Split(server, ":")[0]); err != nil {
				return err
			}
		}
		redirect, err := capture("curl", "--silent", "--show-error", "--max-time", "30", "--output", "/dev/null", "--write-out", "%{http_code}",
			"--header", "Host: "+domain, "http://"+address+"/")
		if err != nil || !strings.HasPrefix(redirect, "3") {
			return errors.Join(err, fmt.Errorf("caddy answered %q", redirect))
		}
		return nil
	}
	writeAndCheck := func(running, address string) error {
		if err := retry(20, func() error {
			if err := run(append(curl, "--upload-file", "release-test-token", file)...); err != nil {
				return err
			}
			return run(append(curl, "--upload-file", "release-test-message", mailbox)...)
		}); err != nil {
			return fmt.Errorf("writing data on release %s: %w", running, err)
		}
		if err := retry(5, func() error { return check(address) }); err != nil {
			return fmt.Errorf("checking release %s: %w", running, err)
		}
		return nil
	}

	// A build that stopped during its test left its candidate registered.
	candidateName := vmAMIName + commands.CandidateAMISuffix
	if err := removeAMI(candidateName); err != nil {
		return err
	}
	candidate, err := b.registerAMI(candidateName, snapshot, release)
	if err != nil {
		return err
	}
	// The snapshot stays for the VM AMI.
	defer func() { failure = errors.Join(failure, run("aws", "ec2", "deregister-image", "--image-id", candidate)) }()
	if err := run("aws", "ec2", "wait", "image-available", "--image-ids", candidate); err != nil {
		return err
	}
	vmID, err := b.launchTestVM(candidate)
	if err != nil {
		return err
	}
	if err := onTestVM(vmID, false, func(address string) error {
		// The console output keeps only the latest lines, so the line from the start of the boot is read first.
		if err := awaitConsole(vmID, clockSynchronized); err != nil {
			return err
		}
		return writeAndCheck(strconv.Itoa(release), address)
	}); err != nil {
		return err
	}
	if publishedRelease == "" {
		fmt.Println("No published release can run the update test, so the release takes the boot test alone.")
		return nil
	}

	if updateVM == "" {
		if err := putPendingSecrets(authKey); err != nil {
			return err
		}
		if updateVM, err = b.launchTestVM(publishedImage); err != nil {
			return err
		}
	} else {
		if err := run("aws", "ec2", "wait", "instance-stopped", "--instance-ids", updateVM); err != nil {
			return err
		}
		if err := putPendingSecrets(authKey); err != nil {
			return err
		}
		if err := run("aws", "ec2", "start-instances", "--instance-ids", updateVM); err != nil {
			return err
		}
	}
	// Deferred first, this runs after the VM has stopped or ended. It deletes the downgrade test's snapshots and the
	// release test's detached volumes, those that a stopped build left included.
	defer func() {
		for _, kind := range []struct {
			list, identifiers, remove, identifierFlag string
			filters                                   []commands.Filter
			ownerArguments                            []string
		}{
			{"describe-snapshots", "Snapshots[].SnapshotId", "delete-snapshot", "--snapshot-id", commands.SnapshotFilters, []string{"--owner-ids", commands.SnapshotOwner}},
			{"describe-volumes", "Volumes[].VolumeId", "delete-volume", "--volume-id", commands.DetachedVolumeFilters, nil},
		} {
			arguments := []string{"aws", "ec2", kind.list, "--filters"}
			for _, filter := range kind.filters {
				arguments = append(arguments, "Name="+filter.Name+",Values="+filter.Value)
			}
			found, err := capture(append(append(arguments, kind.ownerArguments...), "--query", kind.identifiers, "--output", "text")...)
			failure = errors.Join(failure, err)
			for _, identifier := range strings.Fields(found) {
				failure = errors.Join(failure, run("aws", "ec2", kind.remove, kind.identifierFlag, identifier))
			}
		}
	}()
	return onTestVM(updateVM, true, func(address string) error {
		if err := writeAndCheck(publishedRelease, address); err != nil {
			return err
		}
		volume, err := capture("aws", "ec2", "describe-instances", "--instance-ids", updateVM, "--query", "Reservations[0].Instances[0].BlockDeviceMappings[0].Ebs.VolumeId", "--output", "text")
		if err != nil {
			return err
		}
		beforeUpdate, err := capture("aws", "ec2", "create-snapshot",
			"--volume-id", volume,
			"--tag-specifications", "ResourceType=snapshot,Tags=[{Key=Name,Value="+commands.ReleaseTestName+"}]",
			"--query", "SnapshotId", "--output", "text")
		if err != nil {
			return err
		}
		if err := b.publish(b.releaseTestBucket, release); err != nil {
			return err
		}
		// confined ignores the ACPI power button, so EC2 resets the VM after a few minutes, and the update check of the
		// boot that follows installs the candidate.
		if err := run("aws", "ec2", "reboot-instances", "--instance-ids", updateVM); err != nil {
			return err
		}
		if err := awaitConsole(updateVM, "release "+strconv.Itoa(release)+" is the newest"); err != nil {
			return err
		}
		checkCandidate := func() error {
			if err := retry(10, func() error { return check(address) }); err != nil {
				return fmt.Errorf("checking release %d: %w", release, err)
			}
			return nil
		}
		if err := checkCandidate(); err != nil {
			return err
		}
		// The downgrade test restores the disk from before the update. A root volume replacement keeps the VM's NitroTPM and UEFI variables, so the TPM's counter outlasts the disk.
		replaceRootVolume := func(source ...string) error {
			task, err := capture(append([]string{"aws", "ec2", "create-replace-root-volume-task", "--instance-id", updateVM,
				"--query", "ReplaceRootVolumeTask.ReplaceRootVolumeTaskId", "--output", "text"}, source...)...)
			if err != nil {
				return err
			}
			return retry(10, func() error {
				state, err := capture("aws", "ec2", "describe-replace-root-volume-tasks", "--replace-root-volume-task-ids", task,
					"--query", "ReplaceRootVolumeTasks[0].TaskState", "--output", "text")
				if err != nil || state != "succeeded" {
					return errors.Join(err, fmt.Errorf("the root volume replacement is %q", state))
				}
				return nil
			})
		}
		if err := run("aws", "ec2", "wait", "snapshot-completed", "--snapshot-ids", beforeUpdate); err != nil {
			return err
		}
		if err := replaceRootVolume("--snapshot-id", beforeUpdate); err != nil {
			return err
		}
		if err := awaitConsole(updateVM, downgradeRefusal); err != nil {
			return fmt.Errorf("restoring the disk of release %s: %w", publishedRelease, err)
		}
		// The VM's own volume, with the data of the earlier releases, is restored for the next build.
		if err := replaceRootVolume("--volume-id", volume, "--delete-replaced-root-volume"); err != nil {
			return err
		}
		if err := checkCandidate(); err != nil {
			return err
		}
		return run("aws", "ec2", "create-tags", "--resources", updateVM, "--tags", "Key="+releaseTag+",Value="+strconv.Itoa(release))
	})
}

// terminate ends the instances and waits, so that they serve none of the tailnet's Services.
func terminate(instanceIDs ...string) error {
	if err := run(append([]string{"aws", "ec2", "terminate-instances", "--instance-ids"}, instanceIDs...)...); err != nil {
		return err
	}
	return run(append([]string{"aws", "ec2", "wait", "instance-terminated", "--instance-ids"}, instanceIDs...)...)
}

func (b *build) launchTestVM(imageID string) (string, error) {
	return capture("aws", "ec2", "run-instances", "--launch-template", "LaunchTemplateName="+commands.ReleaseTestName, "--image-id", imageID,
		"--instance-type", b.settings["VM_INSTANCE_TYPE"], "--query", "Instances[0].InstanceId", "--output", "text")
}

// onTestVM runs test with the VM's private address once the VM runs. It stops the VM where keep is set and test
// passed, and otherwise terminates it.
func onTestVM(vmID string, keep bool, test func(address string) error) (failure error) {
	defer func() {
		if keep && failure == nil {
			failure = run("aws", "ec2", "stop-instances", "--instance-ids", vmID)
			return
		}
		failure = errors.Join(failure, terminate(vmID))
	}()
	if err := run("aws", "ec2", "wait", "instance-running", "--instance-ids", vmID); err != nil {
		return err
	}
	address, err := capture("aws", "ec2", "describe-instances", "--instance-ids", vmID, "--query", "Reservations[0].Instances[0].PrivateIpAddress", "--output", "text")
	if err != nil {
		return err
	}
	return test(address)
}
