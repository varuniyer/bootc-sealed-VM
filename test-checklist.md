# Test Checklist

Each item names a claim of AGENTS.md and the run or check that settles it.

## The builds and the stack

- The RPM bucket's second policy statement denies `s3:PutObject` and `s3:DeleteObject` to every principal other than the `sealed-go-linux-build` role. A write from another principal must fail on the RPM bucket. The IAM policy simulator accepted the statement.
- instance/fetch-go.sh unpacks on an instance only the archive that Google's key signs, and stops on a VERSION file of another release. It ran into a scratch directory outside an instance, without its `chcon` step, and its runs have checked only an archive with a good signature and the named release.
- The test of Caddy's Go version accepts the latest Caddy release. The first build's caddy-compile stage must pass it. It must run on a build instance.
- The state machine launches a build under its role's policy, which denies `ec2:RunInstances` on an AMI that Fedora's account does not own. The first build must start.
- `vm-resources provision` reports a failed execution it started before a build instance or VM AMI appears. The fake account verified failure reporting and delayed visibility of both executions and instances. In a test account, check the same wait with the operator's `states:DescribeExecution` permission and a launch that fails.
- The stack accepts the launch template's version number. The next stack update by provision or apply-settings must succeed.
- The `sealed-go-linux-build` role changes only EC2 resources that carry the build's tags. The first build must snapshot the volume and register the VM AMI under the role's tag conditions, which passed the IAM policy simulator.
- The confined-configuration stage and the generator step of caddy-compile finish. generate-configuration has run over copies of the sources outside `podman build`, and the stages have not run. Both take the generator from the `main` of confined's CodeCommit repository.
- The selinux-policy stage's `vm-setup` tests pass in the source builder, under the `matchpathcon` that build-toolchain builds. The stage passed under a Fedora 45 image with libselinux 3.12.1 built by build-toolchain's make commands, in place of the builder (2026-12-25). The first build must pass it.

- The build runs on the stacks' services. On 2026-12-24 an EC2 build finished with a local stand-in for the AWS CLI and test signing keys, so the KMS signatures, the S3 cache, the builder's download, the test verdict, and the GitHub release still need a deployed build.
- The projects' checks pass when the test instance runs all six at once. In test-projects' log of a concurrent run on an m9g.2xlarge (2026-12-24), the checks of confined, GoLogDB, and SoloMail failed. The checks of confined and SoloMail passed when each ran alone. GoLogDB's log of a run beside an image build shows one failed test on a dm-flakey ext4 device. The test instance must record a passed verdict.
- A publisher instance finishes `publish-builder` within its three hours on an m9g.2xlarge with a 60 GiB volume, installs Go with `instance/fetch-go.sh` under SELinux, and publishes the builder image with the builder key under the publisher role. The image must fit in one S3 upload of 5 GB. `publish-builder` has run only against a fake machine.
- A project test on a test instance gets AccessDenied for `kms:Sign` on the builder key and for a write to the builder bucket.
- Two publisher runs that overlap leave a published builder whose signature verifies, and the later run's digest recorded.
- A replaced `builder-digest` parameter starts a build through the `sealed-go-linux-build-builder` rule, and the first one starts none.
- A build instance mounts the fetched builder, assembles every stage from it under SELinux enforcing, relinks the kernel, runs the release tools without a network, and runs the image's tailscaled for the release test. `build-image` has run only against a fake machine.
- A stage's command gets no answer from IMDS in the unit that `build-stage` runs in.

## The first release tests

- The boot test finds PHC-clock-sync's synchronized line in the test VM's console output, under confined's prefix. The match has run only against a fake. On a Fedora 45 m9g.medium (2026-12-25), PHC-clock-sync logged the line against the ENA hardware clock within 2 seconds of its start. The first boot test must pass the match under confined.
- build-image's boot test passes on EC2 on the first build: the VM boots the candidate AMI, joins the test tailnet and serves its Services, and curl reaches them through the userspace client's HTTP proxy. It has run only against a fake.
- The update test passes on the second build: confined's reboot after `reboot-instances` ends in the candidate, the console output holds `release <n> is the newest`, and the file and message survive. It has run only against a fake.
- The stack's role for build-image covers each call of both tests, the candidate AMI's registration and deregistration included.
- The release test's VM gets the certificates of the three Services' names from Let's Encrypt's staging service, and curl and openssl verify them under letsencrypt/staging-roots.pem. It has run only against a fake, and the SELinux policy's read of tailscaled's environment file is untested. The first boot test must show a staging issuer, and the first boot of the deployment's VM a production one.
- The test tailnet approves an ephemeral node as the host of the three Services. No run has shown it. The first boot test must reach each Service.
- Tailscale removes the ephemeral nodes of the boot test's VM and the test client, and the update test's VM keeps its node while stopped. A week of builds must show the test tailnet's machine list without boot test nodes whose last activity is over an hour old, the Services reached on each new VM, and the update VM joined under its first node.
- The downgrade test restores the VM's disk from before the update and requires `/var` refused. Its code has run only against a fake, and its IAM grants only through the IAM policy simulator, which cannot show whether a root volume replacement needs a further permission. The method refused the older release on an m9g.medium with a test kernel and init (2026-12-25), and the first release test with a published release must pass it on the deployment's image.

## The first deployment of the sealed image

- A release whose later services fail still installs the next one. A VM running a release whose boot configuration fails must install a newer release from the bucket.
- Secure Boot is on. The image booted on EC2 from an AMI whose UEFI variables hold a test certificate, and its console omits the Secure Boot state. The first boot must show the firmware's state.

- PHC-clock-sync, Caddy, the network wait, the boot configuration, the DHCP client, `release-fetcher`, and the update check run under their generated system call filters. The first boot must show each started with no failed service, a synchronized clock, a certificate for each Caddy name, and the boot configuration's files written. A missing call fails with "Operation not permitted", and network and boot-configuration then reboot the VM.
- The kernel arguments and sysctls hold on the sealed image while GoLogDB, DAVid, SoloMail, Caddy, and tailscaled run. The first boot must show every sysctl read back and no failed service.
- Caddy sends `Strict-Transport-Security` on an alias domain's redirect over TLS. A request to an alias domain must show the header.
- Caddy requests a certificate for an alias domain's MTA-STS name. A new alias domain must receive one.
- With a PGP public key in the repository, Caddy requests a certificate for `openpgpkey.<DOMAIN>`, and a mail client finds the key from the address. `gpg --locate-keys` must find it on a deployment.
- The boot-configuration and tailscale-up services of `vm-boot` have run against a fake IMDS, Parameter Store, and `tailscale`. The first boot must show each succeed with real AWS and tailnet answers.
- dhcp-client configures the ENA interface and /etc/resolv.conf under the transient /etc. The first boot must pass the network service within 90 seconds.
- `tailscale up` joins the tailnet with the one-time key under `--netfilter-mode=off`. A second boot, with the used key still in the secret store, must join again.
- The tailnet approves the tagged VM as the host of `svc:david`, `svc:solomail`, and `svc:gologdb`, the four `tailscale serve --service` commands work, and `tailscale cert` issues a certificate for GoLogDB's Service name, which rests on the node's `CertDomains` holding it. A client in the tailnet must reach GoLogDB on 7001, DAVid on 443, submission on 465, and IMAP on 993 under each Service's MagicDNS name.
- A tailnet client that resolves a Service's name to both address families reaches its port, although the VM's kernel runs without IPv6, and reaches it through userspace-networking tailscaled and the server's Unix socket.
- confined's packet filter attaches on the sealed image, under its kernel, its BPF JIT, and the SELinux policy in enforcing mode. The first boot must show no `packet filter` failure and no SELinux denial of `bpf`. A connection from outside must reach ports 25, 80, and 443, one past a source's limit must be dropped, and `tailscaled` and the services must not reach `169.254.169.254` while the boot configuration and `release-fetcher` do.
- `tailscaled` joins, serves the three Services, and gets GoLogDB's certificate under `connect_tcp_ports` of 53 and 443 and `bind_udp_ports` of 0 and 41641. Its source at v1.106.7 was read, and these lists are untested on a node.
- SoloMail and GoLogDB start with the `GOMEMLIMIT`, message count, and semaphore sizes of settings.json. The generator filled them in, and both servers served under the generated filters in a Podman container, with requests of a few bytes. The first boot must show both serving, and a message over 1 MiB and a GoLogDB value over 256 KiB must get through.
- SoloMail accepts mail on port 25 from the listening socket that confined passes it as `fd/5`. A message sent from outside the VM must arrive.
- A reboot that EC2 requests reaches confined. confined leaves ACPI power events unhandled, so `aws ec2 reboot-instances` on a running VM must show how long EC2 waits before it resets the VM, and /var must mount cleanly afterwards. The vm-resources commands reboot the VM this way.
- /dev/shm and /run refuse to execute a file that a service writes. The first boot must show both mounts' options.
- SoloMail takes its certificate through deSEC with the VM's token and publishes its TLSA record. The first boot must show both.
- vm-resources change-mail-password's IMAP login at SoloMail's Service name accepts the password. A run after the first boot must change nothing.
