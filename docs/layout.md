# Repository Layout

## Build & Provisioning
- `Containerfile` defines the multi-stage build.
- `scripts/` holds the scripts that the rootfs stage copies to `/opt/scripts`: `imds.sh` holds the IMDS session and metadata lookup that `aws-api.sh` and `build-and-publish.sh` source. The other scripts belong to the files that name them below.
- `build-vm-resources.sh` compiles the `vm-resources` binary from `vm-resource-commands/` and writes it to `./vm-resources` (see [Prepare the Machine, Accounts, and Settings](deployment.md#1-prepare-the-machine-accounts-and-settings)).
- `vm-resource-commands/` holds the Go source of `vm-resources`, whose commands `./vm-resources help` lists (see [Deployment & Configuration](deployment.md)), with `machine/`, which holds every call that leaves the program.
- `commands/` holds the Go module of the commands that the VM and the build run (see [Commands](architecture.md)). Its `vm-setup/` holds the `vm-setup` binary, whose `image` command applies the rootfs stage's build-time mutations. Its `vm-boot/` holds the `vm-boot` binary.
- `settings.json` holds the deployment settings (see [Prepare the Machine, Accounts, and Settings](deployment.md#1-prepare-the-machine-accounts-and-settings)), and the names the `vm-resources` commands share with `build-and-publish.sh` or the stack: the VM AMI, this repository's ECR and CodeCommit repositories, the website's and the five projects' CodeCommit repositories, the key aliases, the build instances' name, the build log's key, and the two parameter paths.
- `fetch-url.sh` holds the download with retries, and the lookup of a GitHub repository's latest release tag, that the build's scripts source.
- `install-go.sh` and `google-linux-signing-key.pub` download a Go release from go.dev, which the script accepts only under Google's GPG signature (see [Caddy](architecture.md) and [Compiling Commands](architecture.md)).
- `rebuild-rpm.sh` holds the `rebuild_rpm` function that `bootc/build.sh` and `fedora/rebuild-packages.sh` source (see [Rebuilt Packages](architecture.md)).
- `infrastructure.yaml` is the CloudFormation template for the deployment's resources outside the VM (see [Provision the VM](deployment.md#2-provision-the-vm)).
- `build-and-publish.sh` is the build that each build instance runs (see [Builds](architecture.md)).
- `publish-release.sh` publishes each build's GitHub release (see [Releases](architecture.md)).
- `compile-projects.sh` is the script of the `projects-compile` stage (see [Project Sources](architecture.md)).
- `test-projects.sh` runs each project's `check.sh` on a test instance, and `sources-hash.sh` names the sources of its verdict for that script and `build-and-publish.sh` (see [Tests](architecture.md)).
- `seal.sh` prepares and attaches the Secure Boot and PCR signatures inside the sealing-tools image (see [Signing Keys](hardening.md#boot-chain-and-disk)).
- `docs/` holds the documentation pages that `README.md` indexes.
- `AGENTS.md` holds the rules for work on this repository, and `test-checklist.md` lists the untested claims of `AGENTS.md`.
- `fedora/` holds the base's recipe (see [Base Image](architecture.md)). `install-builder.sh` and `builder.rpmmacros` install the builder, and `fedora.repo` is the package repository that the builder installs from. `download-source-rpms.sh` and `verify-source-rpm.sh` serve the `fedora-source-rpms` stage. `rebuild-packages.sh` is the `fedora-rpms` stage's script, and `rebuilt/` holds one directory for each package it rebuilds (see [Rebuilt Fedora Packages](architecture.md)). `rebuilt.repo`, `manifest.yaml`, `dracut.conf`, `postprocess.sh`, and `compose.sh` serve the `fedora-compose` stage.

## VM Boot and Update Files
- `confined.json` holds the init's steps and services (see [Init](architecture.md)), and `confined.te` and `confined.fc` hold the init's SELinux module.
- `scripts/boot-configuration.sh` runs as root on each boot and renders configuration files from Parameter Store and the secret store (see [Secret Handling](hardening.md#secrets)).
- `scripts/aws-api.sh` calls AWS as the VM's instance role for `scripts/ecr-login.sh` and the `fetch-parameter` command.
- `scripts/bootc-update.sh` and `scripts/ecr-login.sh` check for updates and obtain the registry password, and `scripts/lsblk-by-blkid.sh` is the `lsblk` that the update runs (see [Automatic Updates](architecture.md)).
- The `vm-boot` binary's tailscale-up service joins the tailnet and publishes david and solomail's ports (see [Access](access.md)).
- `scripts/repart-var.sh`, with `scripts/var-volume.sh`, creates `/var`, and `vm-setup unlock-var` unlocks it, with `var/50-var.conf`, its `systemd-repart` definition (see [Disk Encryption](hardening.md#boot-chain-and-disk)).
- `vm-setup enable-phc` turns the clock on (see [Clock](hardening.md#host)).
- `vm-setup var-directories` makes the directories and links under `/var` and the services' directories at each boot (see [Init](architecture.md)).

## Service Directories
- `caddy/` holds `Caddyfile` (static, with `{$VAR}` placeholders filled from Parameter Store), and `build.sh` with `allowed_signers`, the keys it checks Caddy's release tag against (see [Caddy](architecture.md)).
- `tailscale/` holds `fetch-release.sh`, which downloads and checks Tailscale's release, and `distsign-roots.pem`, the two root keys of Tailscale's release signatures (see [Tailscale](architecture.md)).
- `bootc/build.sh` builds bootc's package from its attested release archives (see [Rebuilt Packages](architecture.md)).

## Configuration
- `setup-root-conf.toml` configures the initramfs's `/etc` and `/var` mounts (see [Stateless Configuration](architecture.md)).
- `kernel-arguments.toml` holds the kernel arguments that the build puts on the UKI's command line.
- `modules-load.d/` holds the one list of the modules loaded at boot, from which the build generates the blocklist of every other module (see [Kernel](hardening.md#kernel)).
- `nftables.conf` holds the firewall ruleset (see [Network](hardening.md#network)).
- `containers/` holds the signature policy for image updates (see [Signed Images](architecture.md)). `policy.json` accepts local `containers-storage` images, so the build can install the image it just built. `sigstore-attachments.yaml` turns on sigstore attachments, so the VM reads image signatures from the registry. `sigpolicy.toml` asks `bootc install` to record the image as signed, which bootc's composefs backend honors from bootc 1.17.7 on (bootc#2734), and `policy.json` checks each update's signature as bootc fetches it. `base-image-policy.json` and `SIGSTORE-redhat-release3` are the signature policy and key for Red Hat's Go image (see [Prepare the Machine, Accounts, and Settings](deployment.md#1-prepare-the-machine-accounts-and-settings)).
