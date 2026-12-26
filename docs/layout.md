# Repository Layout

## Build & Provisioning
- `Containerfile` defines the multi-stage build.
- `build-stage/` holds the Go module that defines and runs the build's stages (see [Stages without Podman](architecture.md)).
- `commands/build-vm-resources/` compiles the `vm-resources` binary from `vm-resource-commands/` and writes it to `./vm-resources` (see [Prepare the Machine, Accounts, and Settings](deployment.md#1-prepare-the-machine-accounts-and-settings)).
- `vm-resource-commands/` holds the Go source of `vm-resources`, whose commands `./vm-resources help` lists (see [Deployment & Configuration](deployment.md)), with `machine/`, which holds every call that leaves the program.
- `commands/` holds the Go module of the commands that the VM and the build run (see [Commands](architecture.md)). Its `build-image/` holds the build (see [Builds](architecture.md)), `start-build/` and `test-projects/` are the first programs of the build and test instances, `install-go/`, `build-toolchain/`, `fetch-llvm/`, `build-kernel/`, `compile-selinux-policy/`, `compile-projects/`, `fetch-tailscale-release/`, `compile-caddy/`, `build-site/`, `generate-confined-configuration/`, and `make-image-data/` serve the stages that their names or `Containerfile` give them, `fetch/`, `golang/`, `signed/`, `kconfig/`, `execute/`, `codecommit/`, `sources/`, `formatting/`, `stdio/`, `kmskey/`, `ubigo/`, and `versionlist/` hold what these programs share, `authenticode/` and `uefivars/` write the Secure Boot signature and the AMI's UEFI variable store, and `vm-setup/` holds the `vm-setup` binary, whose `image` command applies the rootfs stage's build-time mutations.
- `commands/publish-builder/` publishes the builder image to the builder bucket (see [Builder Publishing](architecture.md)).
- `instance/fetch-go.sh` runs on the build, test, and publisher instances (see [Builds](architecture.md)).
- `settings.json` holds the deployment settings (see [Prepare the Machine, Accounts, and Settings](deployment.md#1-prepare-the-machine-accounts-and-settings)), and the names the `vm-resources` commands share with the build or the stack: the region, the VM AMI, this repository's CodeCommit repository, the website's and the six projects' CodeCommit repositories, the key aliases, the build and publisher instances' names, the build and publisher logs' keys, and the two parameter paths.
- `commands/golang/` and `google-linux-signing-key.pub` download a Go release from go.dev, which the build accepts only under Google's GPG signature (see [Caddy](architecture.md) and [Compiling Commands](architecture.md)).
- `infrastructure.yaml` is the CloudFormation template for the deployment's resources outside the VM (see [Provision the VM](deployment.md#3-provision-the-vm)).
- `commands/build-image/publish.go` runs signed-go-build to publish each build's GitHub release (see [GitHub Releases](architecture.md)).
- `commands/compile-projects/` is the program of the `projects-compile` stage (see [Project Sources](architecture.md)).
- `commands/test-projects/` builds each project's `./check` with `go build` and runs it on a test instance, and `commands/sources/` names the sources of its verdict for that program and `build-image` (see [Tests](architecture.md)).
- `docs/` holds the documentation pages that `README.md` indexes and the logo that it shows, `logo.svg`.
- `AGENTS.md` holds the rules for work on this repository, and `test-checklist.md` lists the untested claims of `AGENTS.md`.
- `kernel/config-fragment` holds the deployment's kernel options (see [Kernel](architecture.md)).
- `selinux/` holds confined's SELinux module (see [SELinux](hardening.md#host)).
- `ca-bundle/` writes the image's CA certificates (see [CA Certificates](architecture.md)).
- `signing-keys/` holds the public keys that the build checks the kernel's, LLVM's, the reference policy's, and SELinux's releases against, and each release that the `source-builder` stage takes (see [Source Builder](architecture.md)).
- `etc/` holds the image's `passwd`, `group`, `hosts`, `selinux/config`, and `solomail/pgp-public-key.gpg`, the optional PGP public key.

## VM Boot and Update Files
- `confined.json` holds the init's steps and services (see [Init](architecture.md)).
- `commands/vm-boot/` is the `vm-boot` binary, whose boot-configuration service runs as root on each boot and renders configuration files from Parameter Store and the secret store (see [Secret Handling](hardening.md#secrets)).
- The `vm-boot` binary's tailscale-up service joins the tailnet and publishes the ports of DAVid, SoloMail, and GoLogDB (see [Access](access.md)).
- `erofs-verity-image` creates and unlocks `/var` and updates the VM (see [Releases on the VM](architecture.md)).
- `vm-setup enable-phc` turns the clock on (see [Clock](hardening.md#host)).
- `vm-setup var-directories` makes the directories and links under `/var` and the services' directories at each boot (see [Init](architecture.md)).

## Service Directories
- `caddy/` holds `Caddyfile` (static, with `{$VAR}` placeholders filled from Parameter Store), and `allowed_signers`, the keys that `commands/compile-caddy/` checks Caddy's release tag against (see [Caddy](architecture.md)).
- `letsencrypt/` holds `staging-roots.pem`, the roots of Let's Encrypt's staging service, against which the release test verifies (see [Test VMs](architecture.md)).
- `tailscale/` holds `distsign-roots.pem`, the two root keys of Tailscale's release signatures (see [Tailscale](architecture.md)).

## Configuration
- `kernel-command-line` holds the deployment's kernel arguments (see [Kernel Arguments](hardening.md#kernel)).
- `modules-load.d/` holds the one list of the modules loaded at boot (see [Kernel](hardening.md#kernel)).
- `containers/` holds what `commands/ubigo/` verifies Red Hat's Go image with. `base-image-policy.json` is the signature policy, `SIGSTORE-redhat-release3` is its key, and `sigstore-attachments.yaml` turns on sigstore attachments, so the pull reads the signature from the registry (see [Prepare the Machine, Accounts, and Settings](deployment.md#1-prepare-the-machine-accounts-and-settings)).
