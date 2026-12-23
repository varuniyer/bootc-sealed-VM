# Design Choices

## Why bootc

I want the running VM to hold only what a signed build put there. Five choices follow from that goal: the OS is one image, each input from another party is signed, the boot chain is sealed, the init and my servers are written in Go's standard library alone, and nothing logs in.

### One image is the whole OS

The VM's OS is a container image that `Containerfile` and `vm-setup image` define, Podman builds, and each build signs and publishes. It is Fedora, composed from Fedora's signed packages, with the `confined` init, my servers, Caddy, Tailscale, and shell scripts.

bootc makes that image the VM's root. It fetches each update from the registry, stages it, and boots it (see [Automatic Updates](architecture.md)). Its composefs backend gives the root tree one digest, which the boot chain can pin (see [A sealed boot chain](#a-sealed-boot-chain)).

### Signed sources

Every input to the image enters the root, so the build or the VM checks a signature on seven links from a source to the VM. Each Fedora package repository signs its packages (see [Base Image](architecture.md)). Upstream signs the archive of each Fedora package the build rebuilds (see [Rebuilt Fedora Packages](architecture.md)). bootc's release workflow attests the archives bootc is built from (see [Rebuilt Packages](architecture.md)). A Caddy maintainer signs the release tag Caddy is built from (see [Caddy](architecture.md)). Tailscale signs the release that `tailscaled` and `tailscale` come from (see [Tailscale](architecture.md)). Google signs the Go release that compiles the commands in `commands/` and the five projects (see [Compiling Commands](architecture.md)). Each build signs the published image (see [Signed Images](architecture.md)).

A rebuilt package or compiled Go program that a build keeps for later builds enters the image only under the RPM cache key's signature (see [RPM Cache](architecture.md)). The build checks no signature on the site's base images (see [Site](architecture.md)) or on the sources of the five projects, which it takes from my CodeCommit repositories behind the AWS sign-in that already controls the image (see [Project Sources](architecture.md)). Each build also signs the boot chain with a Secure Boot key (see [OS Integrity](hardening.md#boot-chain-and-disk)).

Fedora publishes its bootc base images unsigned ([releng#10624](https://forge.fedoraproject.org/releng/tickets/issues/10624)), and the signing server that would sign them runs only in staging ([infra#13655](https://forge.fedoraproject.org/infra/tickets/issues/13655)). The build therefore trusts no bootc base image and composes its own from signed packages.

### A sealed boot chain

Signed sources cover what enters the build. The seal covers what the VM runs: the firmware boots only the signed image, and `/var` unlocks only for it.

Each build pins the root's composefs digest in a unified kernel image (UKI) when it runs. The VM AMI carries the deployment's Secure Boot certificate, so the firmware boots only a UKI signed with the matching key (see [OS Integrity](hardening.md#boot-chain-and-disk)). The NitroTPM releases `/var`'s key only under a policy that a PCR key signed for the UKI (see [Disk Encryption](hardening.md#boot-chain-and-disk)). The closest comparison is Fedora CoreOS.

Fedora CoreOS signs its packages and OS updates, and its boot chain verifies up to the kernel. On GCE it boots through a shim that Microsoft's UEFI CA signs, which the firmware's default keys trust ([fedora-coreos-tracker#346](https://github.com/coreos/fedora-coreos-tracker/issues/346)). GRUB then loads the initramfs from `/boot` outside any signature ([Unified Kernel Support](https://fedoraproject.org/wiki/Changes/Unified_Kernel_Support_Phase_1)), and the boot checks no digest of its composefs root ([Composefs](https://docs.fedoraproject.org/en-US/fedora-coreos/composefs/)). Its TPM2 encryption of the root binds to no PCR by default and to PCR 7 at most, because the kernel command line changes with every update ([Storage](https://docs.fedoraproject.org/en-US/fedora-coreos/storage/)). Someone holding the disk can therefore change the initramfs, and the TPM still unlocks the root.

The seal closes each of these gaps: the firmware's keys, the initramfs, the root's digest, and the PCR binding. The comparison holds because the image's bootc enforces that digest (see [Digest Enforcement](hardening.md#boot-chain-and-disk)). Fedora CoreOS plans the same sealed images ([fedora-coreos-tracker#1719](https://github.com/coreos/fedora-coreos-tracker/issues/1719)).

### Services in pure Go

The `confined` init and the `david`, `solomail`, and `gologdb` servers are my own projects. Each compiles with module downloads off, so each of their binaries holds its own code and Go's standard library alone (see [Project Sources](architecture.md)). The code that runs as PID 1 and the code that parses calendar, mail, and database requests therefore come from me and from the Go project, under one signed Go release. Caddy and Tailscale, which serve the public web and carry the private network, are third-party programs.

### Operation without a login

Nothing logs into the VM (see [Failed Boots](hardening.md#boot-chain-and-disk) and [Removed Services](hardening.md#services)), so the OS and its configuration change only through a signed image update (see [Signed Images](architecture.md) and [Automatic Updates](architecture.md)) or a Parameter Store change. Because `/etc` resets on every boot (see [Stateless Configuration](architecture.md)), each boot reproduces the configuration that the image, Parameter Store, and the secret store state.

Every change to this repository, a one-line configuration edit included, takes a build. To recover from bad state, reboot the VM or reprovision it (see [FAQ](faq.md)).

### NixOS, Guix, and Ansible

I chose the running system's integrity as the priority, and NixOS and Guix chose build reproducibility. Both pin every source by hash and sign the binaries their caches serve, and Guix also checks that each commit it pulls carries an authorized developer's signature ([Channel Authentication](https://guix.gnu.org/manual/en/html_node/Channel-Authentication.html)). Both therefore verify package provenance more completely than this image.

Neither seals its boot by default. NixOS signs its kernel and initramfs only through [Lanzaboote](https://github.com/nix-community/lanzaboote), a project outside nixpkgs, and protects its store with dm-verity only in images built with [`repart-verity-store.nix`](https://github.com/NixOS/nixpkgs/blob/master/nixos/modules/image/repart-verity-store.nix) and replaced whole. Guix System boots through GRUB, extlinux, or U-Boot, and none of them runs a signed UKI.

Ansible configures a conventional host over SSH, so the host keeps its distribution's boot chain and a login path, and its state can diverge from the configuration between runs.
