# Reprovisioning

`./vm-resources deprovision` removes what `provision` made, and `provision` creates a new VM only after it. It terminates the VM, which deletes its EBS boot volume, and with it everything under `/var`: GoLogDB's data, mail, calendars, contacts, files, Caddy's and SoloMail's certificates, and the VM's Tailscale state. Copy off anything you need first.

It also stops every build, deletes the VM AMI and a release test's candidate AMI with their snapshots, the snapshots and detached volumes that a stopped downgrade test left, the build log, the built kernel trees and compiled Go programs, the published releases, the stack, the IAM user `sealed-go-linux-ses-smtp`, and every parameter `provision` set, and schedules each signing key's deletion after KMS's 7-day minimum. It deletes the `solomail` deSEC token, the TLSA record, and the DNS records `provision` set, except the MX records and `mail.<DOMAIN>`'s A record, so senders keep retrying mail sent before the new VM runs. It keeps the `sealed-go-linux-ip` address, this repository's, the website's, and the six projects' CodeCommit repositories, and the SES identity with its records.

It names the loss and proceeds only after you type `sealed-Go-Linux`. A rerun finishes a run that stopped, and with nothing of `provision`'s left it changes nothing. Follow these steps to reprovision the VM:
1. Run `./vm-resources deprovision`.
2. Delete the `sealed-go-linux-vm` machine in the Tailscale admin console, so the new VM takes its name, and generate a new one-time auth key.
3. Run `./vm-resources set-release-test-tailscale-key` and `./vm-resources set-release-test-ephemeral-tailscale-key`, because `deprovision` deleted the stored keys.
4. Run `./vm-resources provision`.
5. Connect as [Access](access.md) describes.
