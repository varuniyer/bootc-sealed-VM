# Test Checklist

Each item names a claim of AGENTS.md and the run or check that settles it.

## The builds and the stack

- bootc's composefs install records the signature policy. After the first sealed boot, the origin must name `ostree-image-signed:docker://<ECR>:latest`, and an update must pass with `policy.json` as the VM holds it.
- The bootc-rpm and fedora-rpms stages finish under the build instance's rootful podman. The first build must finish them.
- The RPM cache reads and writes through S3 and KMS. A second build with unchanged sources and versions must restore every package, project, and Caddy from the bucket and run no fedora-rpms, projects-compile or caddy-compile stage.
- A compose of every rebuilt package passes both of compose.sh's checks. The first build's compose must pass them.
- The RPM bucket's second policy statement denies `s3:PutObject` and `s3:DeleteObject` to every principal other than the `bootc-build` role. A write from another principal must fail on the RPM bucket. The IAM policy simulator accepted the statement.
- A commit to one project must compile that project alone, and a new Go release must recompile all five.
- The test of Caddy's Go version accepts the latest Caddy release. The first build's caddy-compile stage must pass it. It must run on a build instance.
- The publish sequence works against ECR. After the first build, `aws ecr describe-images` must list `latest` and `candidate` for one image. The tag `sha256-<digest>.sig` must name the same attachment before and after skopeo copies the image to `latest`.
- The build publishes its GitHub release. With a token stored, the first build must create release `v1` with `inputs.txt`, and the second must create `v2`, whose notes list the commits and versions changed since `v1`. publish-release.sh is untested against GitHub.
- The build removes old signature tags from ECR. After the second build, the ECR repository's tags must be `latest`, `candidate`, and one signature tag.
- The build checks each signature it attaches. The first build's log must show `Signature verification OK` twice. It must also show `Verified OK` after the PCR policy's signature and after the image payload's signature.
- `vm-setup image`'s `lsinitrd` check passes on the built initramfs. The first build must pass it.
- AGENTS.md has the state machine end each run's instances. A run in the deployment's account whose instances omit their timer, and one whose second launch fails, both end with the instances terminated, the first after 190 minutes.
- The state machine launches a build under its role's policy, which denies `ec2:RunInstances` on an AMI that Fedora's account does not own. The first build must start.
- `vm-resources provision` reports a failed execution it started before a build instance or VM AMI appears. The fake account verified failure reporting and delayed visibility of both executions and instances. In a test account, check the same wait with the operator's `states:DescribeExecution` permission and a launch that fails.
- The stack accepts the launch template's version number. The next stack update by provision or apply-settings must succeed.
- The `bootc-build` role changes only EC2 resources that carry the build's tags. The first build must snapshot the volume and register the VM AMI under the role's tag conditions, which passed the IAM policy simulator.
- The whole image builds, with `vm-setup image` and `bootc container lint` passing on a tree without PostgreSQL, Stalwart, WireGuard, and NetworkManager. No full `podman build` has run these files. The first build must finish.
- The test instance runs each project's `./check` to a passed verdict, the build waits for it, and a failing check stops the build before the push. The test instance is untested on EC2.
- The confined-configuration stage and the generator step of caddy-compile finish. generate-configuration has run over copies of the sources outside `podman build`, and the stages have not run. Both take the generator from the `main` of confined's CodeCommit repository.
- The projects-compile stage passes on the five CodeCommit sources, and fetch-release.sh takes Tailscale's newest release. The first build must finish them.

## The first deployment of the sealed image

- phc-clock-sync, Caddy, the network wait, and the boot configuration run under their generated system call filters. The first boot must show each started with no failed service, a synchronized clock, a certificate for each Caddy name, and the boot configuration's files written. A missing call fails with "Operation not permitted", and network and boot-configuration then reboot the VM.
- The kernel arguments and sysctls hold on the sealed image while gologdb, david, solomail, Caddy, and tailscaled run. The first boot must show every sysctl read back and no failed service.
- PCR 12 reads the same on two boots of the sealed image. Two boots of a new image must print the same `tpm2_pcrread sha256:12` value before /var stores anything. A second boot with another value leaves /var locked.
- The sealed image unlocks /var under its own PCR 12 and volume key. The first boot of the sealed image must unlock /var.
- The generated module blocklist leaves the VM what it needs. The first boot of the sealed image must show no failed step or service, the same `lsmod` as a boot without /etc/modprobe.d/unused-modules.conf, `/var` unlocked, and the ESP mounted by an update, with no refusal on the console of a module that a step or service needs.
- Caddy sends `Strict-Transport-Security` on an alias domain's redirect over TLS. A request to an alias domain must show the header.
- Caddy requests a certificate for an alias domain's MTA-STS name. A new alias domain must receive one.
- confined boots the sealed image. The first boot's console must show every step ending, every service started, and no reboot, with the SELinux policy loaded and PID 1 in `init_t`.
- The SELinux policy in enforcing mode admits what each step and service does. The first boot must show no denial for confined, caddy, tailscaled, and the david, solomail, gologdb, phc-clock-sync, and dhcp-client processes in `unconfined_service_t`.
- The initramfs leaves PCR 11 at the phases the PCR key signed, so /var unlocks from a confined step after the switch-root. The first and second boots must unlock /var.
- The step after the unlock extends PCR 11. On the first boot, `systemd-cryptsetup` must refuse to unlock /var again from a root shell of a test image.
- The update's copy of bootc runs from its tmpfs. The second build must reach the VM through `bootc-update.sh`.
- The boot-configuration and tailscale-up services of `vm-boot` have run against a fake IMDS, Parameter Store, and `tailscale`. The first boot must show each succeed with real AWS and tailnet answers.
- `vm-setup repart-var` creates /var where no udev runs, and `vm-setup unlock-var` opens it. The first boot must pass both steps, and the second boot must pass them with the NV index present.
- The `modprobe`, `tpm2_pcrextend`, and `vm-setup var-directories` steps pass under SELinux on the sealed image, caddy writes its directories, and bootc-update runs with /var as `vm-setup var-directories` leaves it. The first boot and one update must show this.
- `vm-setup enable-phc`'s netlink requests reload the ENA driver. They equal `devlink`'s, and no kernel has accepted them. The first boot must pass the step.
- `vm-setup enable-phc` and the step that links /dev/ptp_ena give phc-clock-sync a clock. The first boot must show its log line `synchronized to the hardware clock`.
- dhcp-client configures the ENA interface and /etc/resolv.conf under the transient /etc. The first boot must pass the network service within 90 seconds.
- `tailscale up` joins the tailnet with the one-time key under `--netfilter-mode=off`. A second boot, with the used key still in the secret store, must join again.
- The tailnet approves the tagged VM as the host of `svc:david`, `svc:solomail`, and `svc:gologdb`, the four `tailscale serve --service` commands work, and `tailscale cert` issues a certificate for gologdb's Service name, which rests on the node's `CertDomains` holding it. A client in the tailnet must reach gologdb on 7001, david on 443, submission on 465, and IMAP on 993 under each Service's MagicDNS name.
- A tailnet client that resolves a Service's name to both address families reaches its port, although the VM's kernel runs without IPv6, and reaches it through userspace-networking tailscaled and the server's Unix socket.
- The composed tree holds no nftables package. A dependency resolution of the manifest's packages with bootc's `Requires` against Fedora 45 named neither nftables nor podman (2026-12-23), and no compose has run. The first build's package list must show no nftables.
- confined's packet filter attaches on the sealed image, under its kernel, its BPF JIT, and the SELinux policy in enforcing mode. The first boot must show no `packet filter` failure and no SELinux denial of `bpf`. A connection from outside must reach ports 25, 80, and 443, one past a source's limit must get no answer, and `tailscaled` and the services must not reach `169.254.169.254` while the boot configuration and the update check do.
- `tailscaled` joins, serves the three Services, and gets gologdb's certificate under `connect_tcp_ports` of 53 and 443 and `bind_udp_ports` of 0 and 41641. Its source at v1.106.7 was read, and these lists are untested on a node.
- solomail accepts mail on port 25 from the listening socket that confined passes it as `fd/5`. A message sent from outside the VM must arrive.
- bootc-update.sh stages, finalizes, and reboots into an update. The second build's image must boot, and the console must show the fetch.
- A reboot that EC2 requests reaches confined. confined handles no ACPI power event, so `aws ec2 reboot-instances` on a running VM must show how long EC2 waits before it resets the VM, and /var must mount cleanly afterwards. The vm-resources commands reboot the VM this way.
- /dev/shm and /run refuse to execute a file that a service writes. The first boot must show both mounts' options.
- solomail takes its certificate through deSEC with the VM's token and publishes its TLSA record. The first boot must show both.
- vm-resources change-mail-password's IMAP login at solomail's Service name accepts the password. A run after the first boot must change nothing.

- The clang and kCFI kernel is untested. A build must compile it from Fedora's kernel source package, and the first boot must show `CONFIG_CFI=y` and no CFI failure.

## Checks against a specification or an outside service

- The NV index `0x1800000` lies in a range of TPM handles that the TCG's Registry of Reserved TPM 2.0 Handles and Localities leaves to the owner. `vm-setup repart-var` creates the index in the owner hierarchy to pin /var's volume key. Compare the index with the registry.
- The port and socket lists of boot-configuration, tailscale-up, dhcp-client, phc-clock-sync, network, and fstrim are untested, as is Caddy's certificate issuance under its lists. The first boot must show each service succeed.
