# Design Choices

## Why one sealed image

I want the running VM to hold only what a signed build put there. Five choices follow from that goal: the OS is one image, each input from another party is signed, the boot chain is sealed, the init and my servers are written in Go's standard library alone, and nothing logs in.

### One image is the whole OS

The VM's OS is one filesystem image that `Containerfile` and `vm-setup image` define, Podman builds, and each build signs and publishes. It holds a kernel built from kernel.org's stable release, the SELinux reference policy, Mozilla's CA certificates, and Go programs: the `confined` init, my servers, Caddy, and Tailscale.

[EROFS-verity-image](https://github.com/varuniyer/EROFS-verity-image) makes that image the VM's root. It lays out two root slots, installs each newer release into the unused one, and boots it (see [Automatic Updates](architecture.md)). dm-verity gives the image one root hash, which the signed kernel holds (see [A sealed boot chain](#a-sealed-boot-chain)).

### Signed sources

Every input to the image enters the root or builds it, so the build or the VM checks a signature on fifteen links from a source to the VM. Red Hat signs the packages of the bootstrap, whose compiler built the first root of the build's toolchain, and the builder key signs each builder that carries the toolchain on. Each project of the toolchain signs its release (see [Source Builder](architecture.md)).

Red Hat signs the Go image whose Go downloads Google's release, and Google signs the Go release that compiles the commands in `commands/` and the six projects (see [Compiling Commands](architecture.md)). A stable kernel maintainer signs the kernel's release, and a kernel.org account holder signs the LLVM toolchain that builds it (see [Kernel](architecture.md)). A maintainer signs each release of the SELinux reference policy, and another each release of `checkpolicy` and `libsepol` (see [SELinux Policy](architecture.md)). The Go checksum database signs the log that records the CA certificates' module (see [CA Certificates](architecture.md)). A Caddy maintainer signs the release tag Caddy is built from (see [Caddy](architecture.md)). Tailscale signs the release that `tailscaled` and `tailscale` come from (see [Tailscale](architecture.md)). The Go checksum database records the module of Hugo, which renders the website, and TeX Live signs the release that compiles the CV (see [Site](architecture.md)). Each build signs each published release (see [Publishing](architecture.md)).

The built kernel or a compiled Go program that a build keeps for later builds enters the image only under the RPM cache key's signature (see [RPM Cache](architecture.md)). The build takes the sources of the website and of the six projects over TLS alone from my CodeCommit repositories behind the AWS sign-in, which already controls the image (see [Project Sources](architecture.md)). Each build also signs the boot chain with a Secure Boot key (see [OS Integrity](hardening.md#boot-chain-and-disk)).

### A sealed boot chain

Signed sources cover what enters the build. The seal covers what the VM runs: the firmware boots only the signed image, and `/var` unlocks only for it.

Each release's kernel holds the root's dm-verity hash, the command line, and the initramfs. The VM AMI has the deployment's Secure Boot certificate, so the firmware boots only a kernel signed with the matching key (see [OS Integrity](hardening.md#boot-chain-and-disk)). The NitroTPM releases `/var`'s key only under a policy that a PCR key signed for the kernel (see [Disk Encryption](hardening.md#boot-chain-and-disk)). The closest comparison is Fedora CoreOS.

Fedora CoreOS signs its packages and OS updates, and its boot chain verifies up to the kernel. On GCE it boots through a shim that Microsoft's UEFI CA signs, which the firmware's default keys trust ([fedora-coreos-tracker#346](https://github.com/coreos/fedora-coreos-tracker/issues/346)). GRUB then loads the initramfs from `/boot` outside any signature ([Unified Kernel Support](https://fedoraproject.org/wiki/Changes/Unified_Kernel_Support_Phase_1)), and the boot checks no digest of its composefs root ([Composefs](https://docs.fedoraproject.org/en-US/fedora-coreos/composefs/)). Its TPM2 encryption of the root binds to no PCR by default and to PCR 7 at most, because the kernel command line changes with every update ([Storage](https://docs.fedoraproject.org/en-US/fedora-coreos/storage/)). Someone holding the disk can therefore change the initramfs, and the TPM still unlocks the root.

The seal closes each of these gaps: the firmware's keys, the initramfs, the root's digest, and the PCR binding. Fedora CoreOS plans the same sealed images ([fedora-coreos-tracker#1719](https://github.com/coreos/fedora-coreos-tracker/issues/1719)).

### Services in pure Go

The `confined` init and the `david`, `solomail`, and `gologdb` servers are my own projects. Each compiles with module downloads off, so each of their binaries holds its own code and Go's standard library alone (see [Project Sources](architecture.md)). The code that runs as PID 1 and the code that parses calendar, mail, and database requests therefore come from me and from the Go project, under one signed Go release. Caddy and Tailscale, which serve the public web and carry the private network, are third-party programs.

### Operation without a login

Nothing logs into the VM (see [Failed Boots](hardening.md#boot-chain-and-disk) and [Removed Services](hardening.md#services)), so the OS and its configuration change only through a signed release (see [Publishing](architecture.md) and [Automatic Updates](architecture.md)) or a Parameter Store change. Because `/etc` resets on every boot (see [Stateless Configuration](architecture.md)), each boot reproduces the configuration that the image, Parameter Store, and the secret store state.

Every change to this repository, a one-line configuration edit included, takes a build. To recover from bad state, reboot the VM or reprovision it (see [FAQ](faq.md)).

### NixOS, Guix, and Ansible

I chose the running system's integrity as the priority, and NixOS and Guix chose build reproducibility. Both pin every source by hash and sign the binaries their caches serve, and Guix also checks that each commit it pulls carries an authorized developer's signature ([Channel Authentication](https://guix.gnu.org/manual/en/html_node/Channel-Authentication.html)). Both therefore verify package provenance more completely than this image.

Both leave the boot unsealed by default. NixOS signs its kernel and initramfs only through [Lanzaboote](https://github.com/nix-community/lanzaboote), a project outside nixpkgs, and protects its store with dm-verity only in images built with [`repart-verity-store.nix`](https://github.com/NixOS/nixpkgs/blob/master/nixos/modules/image/repart-verity-store.nix) and replaced whole. Guix System boots through GRUB, extlinux, or U-Boot, and none of them runs a signed UKI.

Ansible configures a conventional host over SSH, so the host keeps its distribution's boot chain and a login path, and its state can diverge from the configuration between runs.
