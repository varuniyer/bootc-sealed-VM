# Reprovisioning

`./vm-resources deprovision` removes everything `provision` made, and `provision` creates a new VM only after it. It terminates the VM, which deletes its EBS boot volume, and with it everything under `/var`: the PostgreSQL data, WebDAV files, mail, calendars, and contacts, Caddy's and Stalwart's certificates, and the VM's WireGuard key. Copy off anything you need first.

It also stops every build, deletes the VM AMI with its snapshots, the build log and the rebuilt packages, the stack, whose ECR repository CloudFormation empties, and every parameter `provision` set, and schedules each signing key's deletion after KMS's 7-day minimum. It deletes the `stalwart` deSEC token, the TLSA record that `publish-tlsa` set, and the DNS records `provision` set, except the MX records and `mail.<DOMAIN>`'s A record, so senders keep retrying mail sent before the new VM runs. It keeps the `bootc-ip` address, this repository's, the website's, and the four projects' CodeCommit repositories, and the devices, and clears each device's recorded preshared key hash unless the key is still pending, because a new VM's secret store starts empty. It deletes the `pending-secrets` parameter, so no earlier version of a secret stays in the parameter's history, and 30 seconds later it writes the device keys still pending to a new parameter of that name.

It names the loss and proceeds only after you type `bootc-sealed-vm`. A rerun finishes a run that stopped, and with nothing of `provision`'s left it changes nothing. Follow these steps to reprovision the VM:
1. Run `./vm-resources deprovision`.
2. Give each device a new preshared key with `./vm-resources add-device`, with `--operator` for each operator device. `provision` needs one operator device's key at least (see [Prepare the Machine, Accounts, and Settings](deployment.md#1-prepare-the-machine-accounts-and-settings) and [Access](access.md)).
3. Run `./vm-resources provision`. The devices stay among the new VM's peers.
4. Give each device's tunnel the new VM's WireGuard public key and the device's new preshared key, and verify PostgreSQL access again (see [Access](access.md) and [Verify PostgreSQL Access](deployment.md#3-verify-postgresql-access)).
5. Once Stalwart has its certificate, run `./vm-resources publish-tlsa` (see [Provision the VM](deployment.md#2-provision-the-vm)).
6. Copy the new tunnel CA's certificate to each device that runs a PostgreSQL client (see [Access](access.md) and [Tunnel TLS](hardening.md#network)).
