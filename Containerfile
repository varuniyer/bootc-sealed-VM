# fedora/install-builder.sh installs localhost/fedora-builder from signed Fedora packages, for the
# release build-and-publish.sh chose. Every stage that runs dnf starts from it.

# build-and-publish.sh builds this stage as its own target and tags it localhost/postgresql-rpm, so
# the build of the fedora-base target, which holds the compose privileges, runs no step of it.
FROM localhost/fedora-builder AS postgresql-rpm
COPY postgresql/pgdg-source.repo /etc/yum.repos.d/
COPY postgresql/PGDG-RPM-GPG-KEY-Fedora /etc/pki/rpm-gpg/
COPY fetch-url.sh rebuild-rpm.sh postgresql/build.sh /
RUN bash /build.sh

# build-and-publish.sh verifies the build provenance of bootc's release archives before it builds any
# stage, and tags this stage localhost/bootc-rpm, so the fedora-compose and sealing-tools stages
# take one RPM.
FROM localhost/fedora-builder AS bootc-rpm
COPY bootc-*.tar.zstd rebuild-rpm.sh bootc/build.sh /
RUN bash /build.sh


# build-and-publish.sh copies this stage's source RPMs into fedora-source-rpms/ and looks each one's
# rebuild up in the cache by the source RPM's SHA-256.
FROM localhost/fedora-builder AS fedora-source-rpms
COPY fedora/rebuilt/ /rebuilt/
COPY fedora/download-source-rpms.sh /
RUN bash /download-source-rpms.sh


# build-and-publish.sh builds this stage once for each source RPM whose rebuild the cache lacks, so
# each package builds in a container of its own, and copies its output into fedora-rpms/.
FROM localhost/fedora-builder AS fedora-rpms
ARG source_rpm
COPY fedora/rebuilt/ /rebuilt/
COPY fedora-source-rpms/$source_rpm fetch-url.sh rebuild-rpm.sh fedora/rebuild-packages.sh /
RUN bash /rebuild-packages.sh


FROM localhost/fedora-builder AS fedora-compose
COPY fedora/rebuilt.repo /etc/yum.repos.d/
COPY --from=localhost/postgresql-rpm /rebuilt-rpms/ /rebuilt-rpms/
COPY --from=localhost/bootc-rpm /rebuilt-rpms/ /rebuilt-rpms/
COPY fedora-rpms/ /rebuilt-rpms/
COPY fedora/ /fedora/
RUN /fedora/compose.sh

# build-and-publish.sh builds this stage as its own target and tags it localhost/fedora-base, because
# rpm-ostree's sandbox in the fedora-compose stage needs privileges that no other stage gets. Every
# stage that runs a command in the image's own tree starts from localhost/fedora-base.
FROM scratch AS fedora-base
COPY --from=fedora-compose /target-rootfs/ /


# The commands-compile stage takes this stage's Go, which install-go.sh accepts only under Google's
# signature. build-and-publish.sh installs the same release for the commands it runs itself.
FROM localhost/fedora-builder AS go-release
COPY fetch-url.sh install-go.sh google-linux-signing-key.pub go-version /
RUN bash /install-go.sh "$(</go-version)"


# The module imports only Go's standard library. gofmt -l exits 0 whatever it lists, so the negated
# grep fails the step on any file whose formatting differs and prints its path. The VM's commands go
# to /vm-commands/bin, which the rootfs stage copies, and the build's to /build-commands/bin.
FROM localhost/fedora-builder AS commands-compile
COPY --from=go-release /go /go
COPY commands/ /commands/
WORKDIR /commands
RUN export PATH=/go/bin:$PATH GOTOOLCHAIN=local CGO_ENABLED=0 && ! gofmt -l . | grep . && go vet ./... && go test ./... && go build -trimpath -o /vm-commands/bin/ ./cmd/vm/... && go build -trimpath -o /build-commands/bin/ ./cmd/build/...


# spam-filter-build.sh generates the spam filter's rule set from its latest release tag, which it
# accepts only under the signature of Stalwart Labs' key on the tag's commit.
FROM localhost/fedora-builder AS spam-filter
COPY --from=commands-compile /build-commands/bin/member-text /usr/local/bin/
COPY fetch-url.sh stalwart/spam-filter-build.sh stalwart/spam-filter-allowed_signers /
RUN bash /spam-filter-build.sh


# build-and-publish.sh verifies the Stalwart server and CLI attestations before it builds any stage.
FROM scratch AS stalwart
ADD stalwart-aarch64-unknown-linux-gnu.tar.gz stalwart-cli-aarch64-unknown-linux-gnu.tar.xz /stalwart/
COPY --from=spam-filter /spam-filter/spam-filter-rules.json.gz /stalwart/


# check-plan.sh fails unless this Stalwart release stores every value the plan sets outside its ACME
# settings and the SpamFilterMaintenance task, in a new store and in one that the previous image's
# Stalwart made. build-and-publish.sh builds this stage right after localhost/fedora-base.
FROM localhost/fedora-base AS stalwart-check
COPY --chmod=0755 --from=stalwart /stalwart/stalwart /stalwart/stalwart-cli-aarch64-unknown-linux-gnu/stalwart-cli /usr/bin/
COPY previous-stalwart/ /previous/
COPY stalwart/config.json /etc/stalwart/config.json
COPY --from=commands-compile /vm-commands/bin/stalwart-plan /build-commands/bin/planned-objects /build-commands/bin/plan-differences /usr/local/bin/
COPY stalwart/check-plan.sh stalwart/start-recovery-mode.sh /check/
RUN bash /check/check-plan.sh


# build.sh compiles Caddy from its latest release tag, which it accepts only under a maintainer's
# signature, and fails unless the binary it compiles equals the release binary.
FROM localhost/fedora-builder AS caddy-compile
COPY --from=commands-compile /build-commands/bin/member-text /usr/local/bin/
COPY fetch-url.sh install-go.sh google-linux-signing-key.pub caddy/build.sh caddy/allowed_signers /
RUN bash /build.sh


# build-and-publish.sh builds this stage as its own image and runs seal.sh in it, without a network,
# around each signature that KMS makes. The UKI's composefs digest depends on the bootc that computes
# it, so the stage replaces the builder's bootc, which rpm-ostree requires, with the image's.
FROM localhost/fedora-builder AS sealing-tools
COPY --from=localhost/bootc-rpm /rebuilt-rpms/ /rebuilt-rpms/
RUN dnf install -y --setopt=install_weak_deps=False systemd-ukify systemd-boot-unsigned pesign nss-tools sbsigntools binutils /rebuilt-rpms/bootc-*.rpm
COPY seal.sh /seal.sh


# build-vm-resources.sh builds the vm-resources-binary stage as its own target and writes the
# binary out of it. go.sum pins every module, and the checksum database checks each module the compile downloads.
FROM registry.access.redhat.com/ubi10/go-toolset:latest AS vm-resources-compile
# The tests read settings.json, infrastructure.yaml, and the WireGuard port from beside the module,
# as in the checkout, and go.mod's replace finds commands/ beside it. The image's GOPATH lies in its
# source directory, where ./... would read it.
COPY --chown=1001:0 operator/ /opt/app-root/src/operator/
COPY --chown=1001:0 commands/ /opt/app-root/src/commands/
COPY --chown=1001:0 settings.json infrastructure.yaml /opt/app-root/src/
COPY --chown=1001:0 wireguard/wireguard-port.env /opt/app-root/src/wireguard/
WORKDIR /opt/app-root/src/operator
ENV GOPATH=/tmp/go
RUN ! gofmt -l . | grep . && go vet ./... && go test ./... && CGO_ENABLED=0 go build -mod=readonly -trimpath -o /tmp/vm-resources ./cmd/vm-resources

FROM scratch AS vm-resources-binary
COPY --from=vm-resources-compile /tmp/vm-resources /


# The COPY below is the one list of the SELinux modules. selinux-policy-devel's Makefile's default
# target compiles every .te in /selinux, and the rootfs stage and setup.sh take every .pp it makes.
FROM localhost/fedora-builder AS selinux-modules
RUN dnf install -y --setopt=install_weak_deps=False selinux-policy-devel
COPY caddy/caddy.te caddy/caddy.fc postgresql/postgresql_local.te postgresql/postgresql_local.fc stalwart/stalwart.te stalwart/stalwart.fc phc/chronyd_local.te nftables_local.te /selinux/
RUN make -C /selinux -f /usr/share/selinux/devel/Makefile


FROM localhost/fedora-base AS rootfs

COPY --chown=0:0 --from=caddy-compile /build/caddy /usr/libexec/
COPY --chown=0:0 --from=commands-compile /vm-commands/bin/ /opt/scripts/
COPY --chown=0:0 site/ /usr/share/site/
COPY --chown=0:0 sealed/systemd-boot/signed/ /usr/lib/systemd/boot/efi/
# The server tarball stores its binary without the executable bit.
COPY --chown=0:0 --chmod=0755 --from=stalwart /stalwart/stalwart /stalwart/stalwart-cli-aarch64-unknown-linux-gnu/stalwart-cli /usr/bin/
COPY --chown=0:0 --from=stalwart /stalwart/spam-filter-rules.json.gz /usr/share/stalwart/
COPY --chown=0:0 --from=selinux-modules /selinux/*.pp /usr/share/selinux/packages/bootc-sealed-vm/

COPY fstab                  /etc/fstab
COPY var/crypttab           /etc/crypttab
COPY var/50-var.conf        /usr/lib/repart.d/50-var.conf
COPY setup-root-conf.toml   /usr/lib/composefs/setup-root-conf.toml
COPY kargs.d/console.toml   /usr/lib/bootc/kargs.d/console.toml
COPY kargs.d/root-ro.toml   /usr/lib/bootc/kargs.d/root-ro.toml
COPY kargs.d/import-credentials.toml /usr/lib/bootc/kargs.d/import-credentials.toml
COPY kargs.d/algif-aead.toml /usr/lib/bootc/kargs.d/algif-aead.toml
COPY kargs.d/heap.toml      /usr/lib/bootc/kargs.d/heap.toml
COPY kargs.d/page-shuffle.toml /usr/lib/bootc/kargs.d/page-shuffle.toml
COPY kargs.d/panic.toml     /usr/lib/bootc/kargs.d/panic.toml
COPY kargs.d/initrd-emergency.toml /usr/lib/bootc/kargs.d/initrd-emergency.toml
COPY kargs.d/discovered-partitions.toml /usr/lib/bootc/kargs.d/discovered-partitions.toml
COPY kargs.d/debugfs.toml   /usr/lib/bootc/kargs.d/debugfs.toml
COPY kargs.d/lockdown.toml  /usr/lib/bootc/kargs.d/lockdown.toml
COPY kargs.d/hash-pointers.toml /usr/lib/bootc/kargs.d/hash-pointers.toml
COPY kargs.d/proc-mem.toml  /usr/lib/bootc/kargs.d/proc-mem.toml
COPY kargs.d/ssh-auto.toml  /usr/lib/bootc/kargs.d/ssh-auto.toml
COPY sysctl.d/kernel-restrictions.conf /usr/lib/sysctl.d/kernel-restrictions.conf
COPY modprobe.d/unused-modules.conf /usr/lib/modprobe.d/unused-modules.conf
COPY modules-load.d/vfat.conf /usr/lib/modules-load.d/vfat.conf
COPY modules-load.d/ena.conf /usr/lib/modules-load.d/ena.conf
COPY modules-load.d/wireguard.conf /usr/lib/modules-load.d/wireguard.conf
COPY phc/90-ptp-ena.rules   /usr/lib/udev/rules.d/90-ptp-ena.rules
COPY phc/chrony.conf        /etc/chrony.conf
COPY caddy/Caddyfile        /etc/caddy/Caddyfile
COPY journald.conf          /etc/systemd/journald.conf
COPY service-restrictions.conf           /usr/lib/systemd/service-restrictions.conf
COPY stalwart/run-as-stalwart.conf /usr/lib/systemd/run-as-stalwart.conf
COPY postgresql/pgdata.conf /usr/lib/systemd/pgdata.conf
COPY wireguard/wireguard-port.env /usr/lib/systemd/wireguard-port.env
COPY tmpfiles.d/root.conf   /etc/tmpfiles.d/root.conf
COPY nftables.conf          /etc/sysconfig/nftables.conf
COPY postgresql/postgresql-dirs.conf /usr/lib/tmpfiles.d/postgresql-dirs.conf
COPY caddy/caddy-dirs.conf  /usr/lib/tmpfiles.d/caddy-dirs.conf
COPY stalwart/stalwart-dirs.conf /usr/lib/tmpfiles.d/stalwart-dirs.conf
COPY wireguard/wireguard-dirs.conf /usr/lib/tmpfiles.d/wireguard-dirs.conf
COPY stalwart/config.json   /etc/stalwart/config.json
COPY containers/policy.json /etc/containers/policy.json
COPY image.pub              /etc/pki/containers/image.pub
COPY containers/sigstore-attachments.yaml /etc/containers/registries.d/sigstore-attachments.yaml
COPY containers/sigpolicy.toml /usr/lib/bootc/install/sigpolicy.toml
COPY postgresql/postgresql.conf postgresql/pg_hba.conf postgresql/pg_ident.conf /etc/postgresql/
COPY postgresql/bootstrap.sql /usr/share/boot-postgresql/

COPY setup.sh boot-configuration.sh imds.sh aws-api.sh ecr-login.sh var/repart-var.sh var/unlock-var.sh var/var-volume.sh phc/enable-phc.sh wireguard/wireguard-up.sh postgresql/boot-postgresql.sh postgresql/bootstrap.sh stalwart/stalwart-apply.sh stalwart/start-recovery-mode.sh /opt/scripts/
COPY boot-configuration.service modules-disabled.service phc/enable-phc.service wireguard/wireguard.service wireguard/wireguard-peers.service wireguard/wireguard-peers.timer wireguard/wireguard-peer-traffic.service postgresql/boot-postgresql.service postgresql/postgresql.service caddy/caddy.service caddy/caddy.socket stalwart/stalwart.service stalwart/stalwart-apply.service /usr/lib/systemd/system/
COPY postgresql/boot-postgresql-capabilities.conf /usr/lib/systemd/system/boot-postgresql.service.d/zz-capabilities.conf
COPY stalwart/stalwart-capabilities.conf /usr/lib/systemd/system/stalwart.service.d/zz-capabilities.conf
COPY phc/enable-phc-capabilities.conf /usr/lib/systemd/system/enable-phc.service.d/zz-capabilities.conf
COPY wireguard/wireguard-capabilities.conf /usr/lib/systemd/system/wireguard.service.d/zz-capabilities.conf
COPY wireguard/wireguard-peers-capabilities.conf /usr/lib/systemd/system/wireguard-peers.service.d/zz-capabilities.conf
COPY wireguard/wireguard-peer-traffic-capabilities.conf /usr/lib/systemd/system/wireguard-peer-traffic.service.d/zz-capabilities.conf
COPY phc/chronyd-phc.conf /usr/lib/systemd/system/chronyd.service.d/zz-phc.conf
COPY phc/chronyd-capabilities.conf /usr/lib/systemd/system/chronyd.service.d/zz-capabilities.conf
COPY nftables-capabilities.conf /usr/lib/systemd/system/nftables.service.d/zz-capabilities.conf
COPY networkmanager-restrictions.conf /usr/lib/systemd/system/NetworkManager.service.d/restrictions.conf
COPY nftables-address-families.conf /usr/lib/systemd/system/nftables.service.d/address-families.conf
COPY wireguard/nftables-wireguard-port.conf /usr/lib/systemd/system/nftables.service.d/wireguard-port.conf
COPY var/systemd-repart-var.conf /usr/lib/systemd/system/systemd-repart.service.d/repart-var.conf
COPY var/systemd-cryptsetup@var-after-repart.conf /usr/lib/systemd/system/systemd-cryptsetup@var.service.d/after-repart.conf
COPY var/systemd-cryptsetup@var-unlock.conf /usr/lib/systemd/system/systemd-cryptsetup@var.service.d/unlock.conf
COPY var/var-mount-reboot.conf /usr/lib/systemd/system/var.mount.d/reboot.conf
COPY bootc-fetch-apply-updates-no-ostree-booted-condition.conf /usr/lib/systemd/system/bootc-fetch-apply-updates.timer.d/no-ostree-booted-condition.conf
COPY bootc-fetch-apply-updates-no-ostree-booted-condition.conf /usr/lib/systemd/system/bootc-fetch-apply-updates.service.d/no-ostree-booted-condition.conf
COPY bootc-fetch-apply-updates-hourly.conf /usr/lib/systemd/system/bootc-fetch-apply-updates.timer.d/hourly.conf
COPY bootc-fetch-apply-updates-ecr-login.conf /usr/lib/systemd/system/bootc-fetch-apply-updates.service.d/ecr-login.conf

RUN chmod +x /opt/scripts/* && /opt/scripts/setup.sh


# bootc install computes the composefs digest from the image's layers in container storage, and over
# a multi-layer image that disagrees with the merged tree on some directories' mode and mtime
# (https://github.com/bootc-dev/bootc/issues/2194). One layer holds the whole tree, so the two agree.
FROM scratch AS flattened
COPY --from=rootfs / /
LABEL containers.bootc=1


# build-and-publish.sh tags the flattened stage localhost/flattened, runs seal.sh over it, and then
# builds this stage alone. The UKI's command line carries the composefs digest of the flattened
# stage, which covers every file the image contains outside /boot.
FROM localhost/flattened AS sealed
COPY --chown=0:0 sealed/uki/signed/ /boot/EFI/Linux/
