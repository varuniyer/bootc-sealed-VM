# FAQ

## What if a command keeps waiting for a boot?

The wait in [Verify the First Boot](deployment.md#4-verify-the-first-boot) ends once the console output shows the run's boot request. After you set the region (see [Prepare the Machine, Accounts, and Settings](deployment.md#1-prepare-the-machine-accounts-and-settings)), read the output with `aws ec2 get-console-output --latest --instance-id <INSTANCE_ID>`, which returns the most recent 64 KB. Each line of the init starts with `confined:` and the name of the step or service that wrote it. Fix the cause in Parameter Store or in the repository, and reboot the VM with `aws ec2 reboot-instances --instance-ids <INSTANCE_ID>`. Each boot stores the pending secrets again until a command removes them.

## What if the VM never joins the tailnet?

The tailscale-up service retries until Tailscale accepts the auth key, and the console shows its output. An auth key that expired or was already used needs a new one, and only `provision` sends one, so reprovision (see [Reprovisioning](reprovisioning.md)).

## What if a password was mistyped?

`./vm-resources change-mail-password` replaces the mail password. GoLogDB's administrative password is set only by `provision`, so changing it takes a reprovision (see [Reprovisioning](reprovisioning.md)). The administrative credential changes each project's password while the server runs.

## How do I start a build or read its log?

Nothing logs in to a build instance, so the log it uploads when it ends is the only record of a failed build, and the log bucket keeps the latest build's log alone. After you set the region (see [Prepare the Machine, Accounts, and Settings](deployment.md#1-prepare-the-machine-accounts-and-settings)), start a build with:
```bash
build_state_machine_arn=$(aws cloudformation describe-stacks --stack-name sealed-go-linux --query "Stacks[0].Outputs[?OutputKey=='BuildStateMachineArn'].OutputValue" --output text)
aws stepfunctions start-execution --state-machine-arn "$build_state_machine_arn"
```
Read the log of the latest build that ended with:
```bash
account_id=$(aws sts get-caller-identity --query Account --output text)
aws s3 cp "s3://sealed-go-linux-build-logs-$account_id/build.log" -
```

## How do I change a setting?

Edit `settings.json` and run `./vm-resources apply-settings`. It writes a changed `ACME_EMAIL`, `WEBSITE_ALIAS_DOMAINS`, `MAIL_ALIAS_DOMAINS`, `MTA_STS_MODE`, or `MTA_STS_MAX_AGE` to the VM's parameters. When it changed a parameter, it reboots the VM (see [Stateless Configuration](architecture.md)) and waits as [Verify the First Boot](deployment.md#4-verify-the-first-boot) describes. It then writes the DNS records, so senders fetch the MTA-STS policy again only once the VM serves it, and deletes the records of each alias domain the settings no longer name.

It also deploys `infrastructure.yaml` with `BUILD_INSTANCE_TYPE`, `TEST_INSTANCE_TYPE`, and `PUBLISHER_INSTANCE_TYPE`, points the build and test instances at the newest Fedora cloud AMI of `BUILD_FEDORA_RELEASE`, puts the key policy on each signing key whose policy differs, and makes the RPM cache key and the builder key while no key carries its alias. The next build uses that key while the VM keeps running. It names and refuses a changed `DOMAIN`, `MAIL_USER`, `VM_INSTANCE_TYPE`, `VM_BOOT_VOLUME_SIZE`, or resource name, and a missing Secure Boot, PCR, or image key, which only a new VM takes (see [Reprovisioning](reprovisioning.md)). It looks for those three keys before it changes any key policy. A rerun with unchanged settings changes nothing.

## How do I publish my PGP key?

Export your public key in binary form into this repository, commit it, and push `main`:

```
mkdir -p etc/solomail && gpg --export --output etc/solomail/pgp-public-key.gpg <address>
```

Once the VM has installed the release that holds the key, run `./vm-resources apply-settings`, which writes the A and CAA records of `openpgpkey.<DOMAIN>`. SoloMail then serves the key through [Web Key Directory](https://datatracker.ietf.org/doc/draft-koch-openpgp-webkey-service/), and Caddy proxies `openpgpkey.<DOMAIN>` to it under a certificate of its own, so a mail client such as Thunderbird finds the key from your address. The key needs a user ID with that address, at `<DOMAIN>`. SoloMail refuses a secret key and an armored file.

The key is optional, and mail works the same without it. To stop publishing it, remove the file with `git rm`, push, and run `./vm-resources apply-settings` again, which deletes the records.

## How do I change the mail password?

Run `./vm-resources change-mail-password` from a machine on the tailnet. It changes nothing while SoloMail accepts the typed password over IMAP and no hash from a stopped run is pending. Otherwise it sends the VM the password's hashes for SoloMail and DAVid through `pending-secrets` and reboots the VM.

## How do I change the relay password?

Run `./vm-resources change-relay-password`. It gives the IAM user `sealed-go-linux-ses-smtp` a new access key and deletes the old one. It sends the VM the relay password, which SES derives from the new key's secret, through `pending-secrets`. It records the key's ID and reboots the VM. Each run while no relay password is pending makes another key, and a run that stopped sends the pending one.

## How do I rotate the signing keys?

Reprovision (see [Reprovisioning](reprovisioning.md)), which replaces the Secure Boot, PCR, image, RPM cache, and builder keys and the Secure Boot certificate. A running VM cannot take a new Secure Boot, PCR, or image key: EC2 sets an instance's firmware keys from its AMI at launch, so the firmware would reject a kernel signed with a new Secure Boot key, a release whose TPM policy a new PCR key signed would leave `/var` locked, and the running image holds the image key's public half.

Reprovision also after a build you no longer trust. Such a build could sign with every key while its credentials lasted (see [Signing Keys](hardening.md#boot-chain-and-disk)), and the entries it added to the RPM bucket stay in use (see [RPM Cache](architecture.md)). Reprovisioning empties the RPM bucket and makes new keys.

## What if a release fails?

The VM stays on it. A release whose services fail still installs the next one (see [Automatic Updates](architecture.md)): read the console output to find the cause, fix it in the repository, and push. A release that fails before the update check, in the initramfs, the unlock or mount of `/var`, or the network, reboots again and again. Its repair is a newer release written to the VM's volume from another instance (see [Failures](https://github.com/varuniyer/EROFS-verity-image/blob/main/docs/design.md#failures)), or a reprovision, which deletes `/var`.
