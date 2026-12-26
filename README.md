# sealed-Go-Linux

<p><img src="docs/logo.svg" alt="The logo shows Tux leading three Go gophers, each inside a ring." height="300"></p>

Each blue ring represents the confinement around a service, and the violet ring represents the hardened kernel.

<sub>[Renée French](https://reneefrench.blogspot.com/) designed the Go gopher, and [Takuya Ueda](https://github.com/golang-samples/gopher-vector) vectorized it ([CC BY 3.0](https://creativecommons.org/licenses/by/3.0/)). I added the rings. Larry Ewing (lewing@isc.tamu.edu) created Tux with The GIMP.</sub>

This repository builds a sealed image that runs personal mail, calendar, contact, file, key-value, and web services on one AWS Graviton VM. PID 1 is [confined](https://github.com/varuniyer/confined), an init that confines each service it starts, and [DAVid](https://github.com/varuniyer/DAVid), [SoloMail](https://github.com/varuniyer/SoloMail), and [GoLogDB](https://github.com/varuniyer/GoLogDB) are the servers. All four are written in Go, and each of their binaries holds its own code and Go's standard library alone (see [Project Sources](docs/architecture.md)). Caddy and Tailscale come from their upstream projects.

Caddy serves the public static site on port 443, and it proxies the MTA-STS policy at `mta-sts.<DOMAIN>` and at the same name under each mail alias domain. It can also proxy the Web Key Directory through which SoloMail publishes your PGP public key, which is optional (see [How do I publish my PGP key?](docs/faq.md#how-do-i-publish-my-pgp-key)). SoloMail receives mail on port 25 and sends the mailbox's outbound mail, signed with its own DKIM key, through Amazon SES's SMTP interface. IMAP, submission, CalDAV, CardDAV, WebDAV, and GoLogDB answer only the machines of your tailnet. Every boot renders its configuration from AWS Parameter Store and the VM's secret store (see [Secret Handling](docs/hardening.md#secrets)), and `./vm-resources provision` puts every deployment-specific setting and secret that the VM needs into Parameter Store.

## Why

Nothing logs into the VM. The OS is one image that each build signs. The VM boots only the signed OS, and `/var` unlocks only for a boot that satisfies its TPM policy (see [Boot Chain and Disk](docs/hardening.md#boot-chain-and-disk)). Only a signed release changes the OS. The build checks a signature on each package, archive, and release the image takes from elsewhere, with the exceptions that [Design Choices](docs/design.md) names. That page also compares the design with Fedora CoreOS, NixOS, Guix, and Ansible.

## Quickstart

You need an AWS account, a domain on deSEC, and a Tailscale tailnet with MagicDNS and HTTPS certificates turned on, and Amazon SES must send for the domain (see [Deployment & Configuration](docs/deployment.md#1-prepare-the-machine-accounts-and-settings)).

1. Prepare this machine as [Deployment & Configuration](docs/deployment.md#1-prepare-the-machine-accounts-and-settings) describes, then compile `./vm-resources`:
   ```bash
   go -C commands run ./build-vm-resources
   ```
2. Edit `settings.json`, adding `RELEASE_TEST_DOMAIN`, then commit the change. [Deployment & Configuration](docs/deployment.md#1-prepare-the-machine-accounts-and-settings) describes each setting and the release test's tailnet.
3. Reserve the VM's address, and store two reusable auth keys of the release test's tailnet, the second one ephemeral:
   ```bash
   ./vm-resources reserve-address
   ./vm-resources set-release-test-tailscale-key
   ./vm-resources set-release-test-ephemeral-tailscale-key
   ```
4. Create this repository's, the website's, the six projects', and signed-go-build's CodeCommit repositories and push `main` to each. The commands below push this repository, and [Deployment & Configuration](docs/deployment.md#1-prepare-the-machine-accounts-and-settings) covers the other eight:
   ```bash
   ./vm-resources create-codecommit-repositories
   git config credential.https://git-codecommit.<REGION>.amazonaws.com.helper '!aws codecommit credential-helper $@'
   git config credential.https://git-codecommit.<REGION>.amazonaws.com.UseHttpPath true
   origin_url=$(git remote get-url origin)
   git remote set-url --add --push origin "$origin_url"
   git remote set-url --add --push origin https://git-codecommit.<REGION>.amazonaws.com/v1/repos/sealed-Go-Linux
   git push origin main
   ```
5. Create the keys and the stack. The first `provision` starts a publisher instance, which publishes the first builder, and stops. Go on once Parameter Store holds the builder's digest:
   ```bash
   ./vm-resources provision
   ```
6. Create a deSEC token-management token named `token-management` and a one-time Tailscale auth key, then provision the VM. The command prompts for its secrets, starts the first build, and waits until the VM's first boot has stored them:
   ```bash
   ./vm-resources provision
   ```
7. Connect as [Access](docs/access.md) describes.

## Documentation

- [Design Choices](docs/design.md) explains why the VM runs a sealed image and compares the choice with other tools.
- [Architecture](docs/architecture.md) describes how the build composes, signs, and publishes each release, what the VM runs, and how it updates itself.
- [Deployment & Configuration](docs/deployment.md) covers the settings, the secrets, and what `provision` creates.
- [Access](docs/access.md) covers the tailnet, mail, calendars, contacts, files, and GoLogDB.
- [Reprovisioning](docs/reprovisioning.md) covers `deprovision` and the steps to a new VM.
- [FAQ](docs/faq.md) answers recovery questions and how-tos.
- [Hardening](docs/hardening.md) describes the boot chain, the network, the services, the kernel, and the handling of secrets.
- [Post-Quantum Cryptography](docs/post-quantum.md) lists what each connection and key offers against a quantum computer.
- [Repository Layout](docs/layout.md) names what each file and directory holds.
