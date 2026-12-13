# FAQ

## What if a command keeps waiting for PostgreSQL?

If the wait in [Verify PostgreSQL Access](deployment.md#3-verify-postgresql-access) does not end, set the region (see [Prepare the Machine, Accounts, and Settings](deployment.md#1-prepare-the-machine-accounts-and-settings)), then read the console output with `aws ec2 get-console-output --latest --instance-id <INSTANCE_ID>` and reboot the VM with `aws ec2 reboot-instances --instance-ids <INSTANCE_ID>`. Check that this machine's WireGuard interface names the VM's current public key (see [Access](access.md)), because `wg show` lists a handshake only once the keys match.

## What if psql rejects the `experiments` password after provisioning?

If psql reports `password authentication failed for user "experiments"` for the password you meant to set, the bootstrap succeeded with a mistyped one. Every boot skips the bootstrap once the PostgreSQL data directory exists (see `postgresql/boot-postgresql.sh`), so a reboot keeps the mistyped password. If you know the mistyped password, connect with it (see [Access](access.md)) and run psql's `\password`, which hashes the new password before sending it. A role can change its own password. Otherwise you can recover only by reprovisioning, because `postgres` authenticates only by peer on the VM's local socket (see `postgresql/pg_hba.conf`) and nothing logs into the VM (see [Why bootc](design.md)). Reprovisioning deletes everything under `/var` (see [Reprovisioning](reprovisioning.md)). Until PostgreSQL or Stalwart stores your data, `/var` holds nothing you need.

## How do I see how many bytes the VM exchanged with each WireGuard peer?

`wireguard-peer-traffic.service` samples the kernel's per-peer byte counters on `wg0` every minute. After each UTC hour, it prints a console line for each peer that exchanged traffic with the VM that hour, such as `2026-12-04T13:00Z laptop sent=1203462 received=88120`. A device's line names the device, and a job's line names its block and job number, such as `job-3-42`. `sent` counts the bytes the VM sent the peer through every service, plus WireGuard's overhead, and `received` the bytes the VM received from it. A stop, a reboot included, prints the hour's totals up to the last sample, and a start within the same hour counts from its first read of the counters and prints the rest of the hour on lines of its own.

After you set the region (see [Prepare the Machine, Accounts, and Settings](deployment.md#1-prepare-the-machine-accounts-and-settings)), read the lines with `aws ec2 get-console-output --latest --instance-id <INSTANCE_ID>`, which returns the most recent 64 KB of console output.

## How do I start a build or read its log?

Nothing logs in to a build instance, so the log it uploads when it ends is the only record of a failed build, and the bucket keeps the latest build's log alone. After you set the region (see [Prepare the Machine, Accounts, and Settings](deployment.md#1-prepare-the-machine-accounts-and-settings)), start a build with:
```bash
build_state_machine_arn=$(aws cloudformation describe-stacks --stack-name bootc --query "Stacks[0].Outputs[?OutputKey=='BuildStateMachineArn'].OutputValue" --output text)
aws stepfunctions start-execution --state-machine-arn "$build_state_machine_arn"
```
Read the log of the latest build that ended with:
```bash
account_id=$(aws sts get-caller-identity --query Account --output text)
aws s3 cp "s3://bootc-build-logs-$account_id/build.log" -
```

## How do I change a setting?

Edit `settings.json` and run `./vm-resources apply-settings`. It writes a changed `ACME_EMAIL`, `WEBSITE_ALIAS_DOMAINS`, `MAIL_ALIAS_DOMAINS`, `MTA_STS_MODE`, or `MTA_STS_MAX_AGE` to the VM's parameters. When it changed a parameter, it reboots the VM (see [Stateless Configuration](architecture.md)) and waits as [Verify PostgreSQL Access](deployment.md#3-verify-postgresql-access) describes. It then writes the DNS records, so senders fetch the MTA-STS policy again only once the VM serves it, and deletes the records of each alias domain the settings no longer name.

It also deploys `infrastructure.yaml` with `BUILD_INSTANCE_TYPE`, points the build instances at the newest Fedora cloud AMI of `BUILD_FEDORA_RELEASE`, puts the key policy on each signing key whose policy differs, and makes the RPM cache key while no key carries its alias, which the next build takes without a reboot. It names and refuses a changed `DOMAIN`, `MAIL_USER`, `VM_INSTANCE_TYPE`, `VM_BOOT_VOLUME_SIZE`, or resource name, and a missing Secure Boot, PCR, or image key, which only a new VM takes (see [Reprovisioning](reprovisioning.md)). It looks for those three keys before it changes any key policy. A rerun with unchanged settings changes nothing.

## How do I change the mail password?

On every boot, `stalwart-apply.sh` sets the mail password from the hash that `boot-configuration.sh` stored, so a password changed from a mail client lasts only until the next boot. To change it, run `./vm-resources change-mail-password` without first setting the new password from a mail client. It changes nothing while the VM's Stalwart accepts the typed password over WireGuard and no hash from a stopped run is pending, so it also changes nothing for a password already set from a mail client. Otherwise it sends the VM the password's bcrypt hash through `pending-secrets` and reboots the VM.

## How do I change the relay password?

Generate a new password for the alias `<MAIL_USER>@<DOMAIN>` in Forward Email, then run `./vm-resources change-relay-password`, which takes a password as `provision` does (see [Prepare the Machine, Accounts, and Settings](deployment.md#1-prepare-the-machine-accounts-and-settings)). It sends the VM the password through `pending-secrets`, records its SHA-256, and reboots the VM. It changes nothing while Parameter Store records the typed password's SHA-256 and no relay password from a stopped run is pending.

## How do I rotate the signing keys?

Reprovision (see [Reprovisioning](reprovisioning.md)), which replaces the Secure Boot, PCR, image, and RPM cache keys and the Secure Boot certificate. A running VM cannot take a new key: EC2 sets an instance's firmware keys from its AMI at launch, so the firmware would reject an update signed with a new Secure Boot key, and a UKI whose policy the new PCR key signed would leave `/var` locked.

Reprovision also after a build you no longer trust. Such a build could sign with every key while its credentials lasted (see [Signing Keys](hardening.md#boot-chain-and-disk)), and the entries it added to the bucket of rebuilt packages stay in use (see [Rebuilt-Package Cache](architecture.md)). Reprovisioning empties that bucket and makes new keys.

## What if an update fails to boot?

bootc's composefs backend keeps the previous deployment as a second boot entry. The entries carry no boot counter, so systemd-boot keeps choosing the failed one. Only its boot menu selects the other, and nothing reaches the menu. An update that fails in the initramfs, or whose `/var` does not unlock or mount, reboots the VM again and again (see [Failed Boots](hardening.md#boot-chain-and-disk)). Read the console output to find the cause, fix it in the repository, and reprovision.
