# Test Checklist

Each item names a claim of AGENTS.md and the run or check that settles it.

## The builds and the stack

- bootc's composefs install records the signature policy. After the first sealed boot, the origin must name `ostree-image-signed:docker://<ECR>:latest`, and an update must pass with `policy.json` as the VM holds it.
- The build pulls the previous image with `podman pull --signature-policy containers/policy.json`. The second build's log must show the pull pass.
- The postgresql-rpm, bootc-rpm, and fedora-rpms stages finish under the build instance's rootful podman. The first build must finish them. Check that PostgreSQL 19 was built without LLVM.
- The RPM cache reads and writes through S3 and KMS. The second build's log must show `Verified OK` once for each package and no fedora-rpms stage.
- A compose of all 15 rebuilt packages passes both of compose.sh's checks. The first build's compose must pass them.
- The stalwart-check stage passes under `podman build`. The first build's log must show that it passed on a new store, and the second build's log must show that it passed again on the previous image's store.
- The RPM bucket's second policy statement denies `s3:PutObject` and `s3:DeleteObject` to every principal other than the `bootc-build` role. A write from another principal must fail on the RPM bucket. The IAM policy simulator accepted the statement.
- The test of Caddy's Go version accepts the latest Caddy release. The first build's caddy-compile stage must pass it. It must run on a build instance.
- The publish sequence works against ECR. After the first build, `aws ecr describe-images` must list `latest` and `candidate` for one image. The tag `sha256-<digest>.sig` must name the same attachment before and after skopeo copies the image to `latest`.
- The build removes old signature tags from ECR. After the second build, the ECR repository's tags must be `latest`, `candidate`, and one signature tag.
- The build checks each signature it attaches. The first build's log must show `Signature verification OK` twice. It must also show `Verified OK` after the PCR policy's signature and after the image payload's signature.
- setup.sh's `lsinitrd` check passes on the built initramfs. The first build must pass it.
- The state machine launches a build under its role's policy, which denies `ec2:RunInstances` on an AMI that Fedora's account does not own. The first build must start.
- `vm-resources provision` reports a failed execution it started before a build instance or VM AMI appears. The fake account verified failure reporting and delayed visibility of both executions and instances. In a test account, check the same wait with the operator's `states:DescribeExecution` permission and a launch that fails.
- The stack accepts the launch template's version number. The next stack update by provision or apply-settings must succeed.
- The `bootc-build` role changes only EC2 resources that carry the build's tags. The first build must snapshot the volume and register the VM AMI under the role's tag conditions, which passed the IAM policy simulator.

## The first deployment of the sealed image

- A unit that states `Requires=nftables.service` does not start when nftables.conf's ruleset fails to load. A boot with a broken ruleset must show it.
- NetworkManager starts under service-restrictions.conf and networkmanager-restrictions.conf on the sealed image, whose /var starts empty. Two enforcing Rawhide test guests verified the split with a virtual NIC and fixture network services. The first sealed boot must show address assignment and name resolution on ENA with no NetworkManager denial.
- The kernel arguments and sysctls hold on the sealed image while PostgreSQL, Caddy, and Stalwart run. The first boot must show every sysctl read back and no failed unit.
- PCR 12 reads the same on two boots of the sealed image. Two boots of a new image must print the same `tpm2_pcrread sha256:12` value before /var stores anything. A second boot with another value leaves /var locked.
- The sealed image unlocks /var under its own PCR 12 and volume key. The first boot of the sealed image must unlock /var.
- systemd-gpt-auto-generator applies the image policy's `root` and `esp` terms to a discovered root. A boot of the sealed image must show whether the generator reads the disk under the image's composefs root.
- modules-disabled.service runs after every module load. The first boot must show the same `lsmod` with the unit as without it, because no unit in the unit's `After=` list marks the end of udev's coldplug.
- The generated module blocklist leaves the VM what it needs. The first boot of the sealed image must show no failed unit, the same `lsmod` as a boot without /etc/modprobe.d/unused-modules.conf, nftables.conf's ruleset loaded, `/var` unlocked, and the ESP mounted by an update, with no `install` refusal of a module in the journal that a unit needs.
- setup.sh's loop finds this repository's 13 unit files as the unowned ones. The first build's log must name exactly boot-configuration, boot-postgresql, caddy, enable-phc, modules-disabled, postgresql, stalwart-apply, stalwart, wireguard, wireguard-peer-traffic, wireguard-sync, and the caddy socket and wireguard-sync timer, and no other unit.
- The unit-reachability stage passes on the finished rootfs. The first build must pass `TestComposedTree`, and its log's D-Bus, device, and failure starts must hold no unit the VM should not run.
- The preset leaves the units that the VM runs enabled. The first build's `systemctl list-unit-files --state=enabled` must list the preset's units, the units that setup.sh enabled, and no other unit, and the first sealed boot must show no failed unit and the same `systemctl list-units` as a boot with Fedora's presets.
- wireguard-sync runs under its unit. The first boot must run the binary under wireguard-sync.service.
- Caddy sends `Strict-Transport-Security` on an alias domain's redirect over TLS. A request to an alias domain must show the header.
- Caddy requests a certificate for an alias domain's MTA-STS name. A new alias domain must receive one.
- A command that adds pending secrets reboots the VM and removes the boot secrets after a boot that read them. A run against a real VM must show the reboot.
- deprovision deletes `pending-secrets` and writes the kept device keys 30 seconds later. A run against a real account must delete and recreate the parameter.
- PostgreSQL 19 runs under the repository's bounds and with JIT disabled. A sort past 5 GB must hit `temp_file_limit`, a transaction idle for 10 minutes must hit `idle_in_transaction_session_timeout`, and `SHOW jit` must report `off`. PostgreSQL 17.12 read back `off` after bootstrap and restart.
- The mailbox runs under its bounds. A JMAP submission while the queue holds 5 GiB must fail, and mail that arrives past the 40 GiB quota must wait in the queue.

## Checks against a specification or an outside service

- The NV index `0x1800000` lies in a range of TPM handles that the TCG's Registry of Reserved TPM 2.0 Handles and Localities leaves to the owner. repart-var.sh creates the index in the owner hierarchy to pin /var's volume key. Compare the index with the registry.
- deSEC accepts the run tokens, Stalwart writes the DNS-01 challenge through deSEC, and Let's Encrypt issues the certificate. The first provision against the real deSEC must pass, and Stalwart must receive the certificate.
- Forward Email's generated passwords meet the 20-character minimum. Measure the passwords that Forward Email generates.
- Apple's verifier accepts the tunnel CA and a leaf for the tunnel name. Run the verifier against the CA.
