# bootc-sealed-vm

This repository builds a sealed bootc image of Fedora that runs personal mail, calendar, contact, file, key-value, and web services on one AWS Graviton VM. PID 1 is [confined](https://github.com/varuniyer/confined), an init that confines each service it starts, and [david](https://github.com/varuniyer/david), [solomail](https://github.com/varuniyer/solomail), and [gologdb](https://github.com/varuniyer/gologdb) are the servers. All four are written in Go, and each of their binaries holds its own code and Go's standard library alone (see [Project Sources](docs/architecture.md)). Caddy and Tailscale come from their upstream projects.

Caddy serves the public static site on port 443, and it proxies the MTA-STS policy at `mta-sts.<DOMAIN>` and at the same name under each mail alias domain. solomail receives mail on port 25 and sends the mailbox's outbound mail, signed with its own DKIM key, through Amazon SES's SMTP interface. IMAP, submission, CalDAV, CardDAV, WebDAV, and gologdb answer only the machines of your tailnet. Every boot renders its configuration from AWS Parameter Store and the VM's secret store (see [Secret Handling](docs/hardening.md#secrets)), and `./vm-resources provision` puts every deployment-specific setting and secret that the VM needs into Parameter Store.

## Why

Nothing logs into the VM. The OS is a container image that each build signs. The VM boots only the signed OS, and `/var` unlocks only for a boot that satisfies its TPM policy (see [Boot Chain and Disk](docs/hardening.md#boot-chain-and-disk)). Only a signed image update changes the OS. The build checks a signature on each package, archive, and release the image takes from elsewhere, with the exceptions that [Design Choices](docs/design.md) names. That page also compares the design with Fedora CoreOS, NixOS, Guix, and Ansible.

## Quickstart

You need an AWS account, a domain on deSEC, and a Tailscale tailnet with MagicDNS and HTTPS certificates turned on, and Amazon SES must send for the domain (see [Deployment & Configuration](docs/deployment.md#1-prepare-the-machine-accounts-and-settings)).

1. Prepare this machine as [Deployment & Configuration](docs/deployment.md#1-prepare-the-machine-accounts-and-settings) describes, then compile `./vm-resources`:
   ```bash
   ./build-vm-resources.sh
   ```
2. Edit `settings.json`, and the registry's region in `containers/policy.json`, then commit the change. [Deployment & Configuration](docs/deployment.md#1-prepare-the-machine-accounts-and-settings) describes each setting.
3. Reserve the VM's address:
   ```bash
   ./vm-resources reserve-address
   ```
4. Create this repository's, the website's, and the four projects' CodeCommit repositories and push `main` to each. The commands below push this repository, and [Deployment & Configuration](docs/deployment.md#1-prepare-the-machine-accounts-and-settings) covers the other five:
   ```bash
   ./vm-resources create-codecommit-repositories
   git config credential.https://git-codecommit.<REGION>.amazonaws.com.helper '!aws codecommit credential-helper $@'
   git config credential.https://git-codecommit.<REGION>.amazonaws.com.UseHttpPath true
   git remote add codecommit https://git-codecommit.<REGION>.amazonaws.com/v1/repos/bootc-sealed-vm
   git push codecommit main
   ```
5. Create a deSEC token-management token named `token-management` and a one-time Tailscale auth key, then provision the VM. The command prompts for its secrets, starts the first build, and waits until the VM's first boot has stored them:
   ```bash
   ./vm-resources provision
   ```
6. Finish the VM's Tailscale setup (see [Verify the First Boot](docs/deployment.md#3-verify-the-first-boot)), and connect as [Access](docs/access.md) describes.

## Documentation

- [Design Choices](docs/design.md) explains why the VM runs a sealed bootc image and compares the choice with other tools.
- [Architecture](docs/architecture.md) describes how the build composes, signs, and publishes the image, what the VM runs, and how it updates itself.
- [Deployment & Configuration](docs/deployment.md) covers the settings, the secrets, and what `provision` creates.
- [Access](docs/access.md) covers the tailnet, mail, calendars, contacts, files, and gologdb.
- [Reprovisioning](docs/reprovisioning.md) covers `deprovision` and the steps to a new VM.
- [FAQ](docs/faq.md) answers recovery questions and how-tos.
- [Hardening](docs/hardening.md) describes the boot chain, the network, the services, the kernel, and the handling of secrets.
- [Post-Quantum Cryptography](docs/post-quantum.md) lists what each connection and key offers against a quantum computer.
- [Repository Layout](docs/layout.md) names what each file and directory holds.
