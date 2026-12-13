# bootc-sealed-vm

This repository builds a sealed bootc image of Fedora that runs personal web and mail services on one AWS Graviton VM. Every boot renders its configuration from AWS Parameter Store and the VM's secret store (see [Secret Handling](docs/hardening.md#secrets)). `./vm-resources provision` puts every deployment-specific setting and secret the VM needs into Parameter Store. Caddy serves the public static site, and the MTA-STS policy at `mta-sts.<DOMAIN>` and at the same name under each mail alias domain, on port 443. Stalwart receives mail for `<DOMAIN>` on port 25 and sends the mailbox's outbound mail, signed with its own DKIM key, through Forward Email's SMTP relay. PostgreSQL and Stalwart's IMAP, submission, JMAP, CalDAV, CardDAV, and WebDAV answer only WireGuard peers: the operator's devices, and the jobs that a project's PostgreSQL schema admits.

```mermaid
flowchart LR
  operator(["Operator"])
  subgraph build ["Build"]
    codecommit["CodeCommit: this repository and the website"]
    instance["Build instance"]
    kms["KMS signing keys"]
    ecr["ECR repository: signed image"]
  end
  subgraph run ["Run"]
    parameters["Parameter Store"]
    vm["VM: sealed bootc image"]
  end
  internet(["Internet"])
  peers(["WireGuard peers: devices and jobs"])
  relay(["Forward Email relay"])
  operator -- "git push" --> codecommit
  codecommit -- "push or daily rule" --> instance
  instance -- "sign" --> kms
  instance -- "push image and signature" --> ecr
  ecr -- "hourly signed pull, then reboot" --> vm
  operator -- "vm-resources" --> parameters
  parameters -- "each boot" --> vm
  internet -- "80, 443, 25" --> vm
  peers -- "PostgreSQL, IMAP, JMAP, WebDAV" --> vm
  vm -- "outbound mail on 465" --> relay
```

## Why

Nothing logs into the VM. The OS is a container image that each build signs. The firmware boots only that signed image, and `/var` unlocks only for it. The VM therefore changes only through a signed image update or a Parameter Store change. The build checks a signature on each package, archive, and release the image takes from elsewhere, with the exceptions that [Design Choices](docs/design.md) names. That page also compares the design with Fedora CoreOS, NixOS, Guix, and Ansible.

## Quickstart

You need an AWS account, a domain on deSEC, and a Forward Email account whose alias `<MAIL_USER>@<DOMAIN>` can send for the domain (see [Deployment & Configuration](docs/deployment.md#1-prepare-the-machine-accounts-and-settings)).

1. Install Podman, git, the AWS CLI, and wireguard-tools, sign the AWS CLI in as an identity that can create IAM roles, and compile `./vm-resources`:
   ```bash
   ./build-vm-resources.sh
   ```
2. Edit `settings.json`, and the registry's region in `containers/policy.json`, then commit the change. [Deployment & Configuration](docs/deployment.md#1-prepare-the-machine-accounts-and-settings) describes each setting.
3. Reserve the VM's address, and add this machine as an operator device, whose keys stay outside the repository:
   ```bash
   ./vm-resources reserve-address
   (umask 077; wg genkey > ~/vm-wireguard.key; wg genpsk > ~/vm-wireguard.psk)
   { wg pubkey < ~/vm-wireguard.key; cat ~/vm-wireguard.psk; } | ./vm-resources add-device --operator <NAME>
   ```
4. Create the two CodeCommit repositories and push `main` to each. The commands below push this repository, and [Deployment & Configuration](docs/deployment.md#1-prepare-the-machine-accounts-and-settings) covers the website's:
   ```bash
   ./vm-resources create-codecommit-repositories
   git config credential.https://git-codecommit.<REGION>.amazonaws.com.helper '!aws codecommit credential-helper $@'
   git config credential.https://git-codecommit.<REGION>.amazonaws.com.UseHttpPath true
   git remote add codecommit https://git-codecommit.<REGION>.amazonaws.com/v1/repos/bootc-sealed-vm
   git push codecommit main
   ```
5. Create a deSEC token-management token named `token-management`, then provision the VM. The command prompts for its secrets, starts the first build, and waits for the VM to answer over WireGuard, so bring this machine's tunnel up while it waits (see [Access](docs/access.md)):
   ```bash
   ./vm-resources provision
   ```
6. Once Stalwart has its certificate, publish the TLSA record, and connect as [Access](docs/access.md) describes:
   ```bash
   ./vm-resources publish-tlsa
   ```

## Documentation

- [Design Choices](docs/design.md) explains why the VM runs a sealed bootc image and compares the choice with other tools.
- [Architecture](docs/architecture.md) describes how the build composes, signs, and publishes the image, and how the VM updates itself.
- [Deployment & Configuration](docs/deployment.md) covers the settings, the secrets, and what `provision` creates.
- [Access](docs/access.md) covers WireGuard devices, PostgreSQL, WebDAV, mail, calendars, contacts, and jobs.
- [Reprovisioning](docs/reprovisioning.md) covers `deprovision` and the steps to a new VM.
- [FAQ](docs/faq.md) answers recovery questions and operator how-tos.
- [Hardening](docs/hardening.md) describes the boot chain, the network, the services, the kernel, and the handling of secrets.
- [Post-Quantum Cryptography](docs/post-quantum.md) lists what each connection and key offers against a quantum computer.
- [Repository Layout](docs/layout.md) names what each file and directory holds.
