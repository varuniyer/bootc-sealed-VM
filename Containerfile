# fedora/install-builder.sh installs localhost/fedora-builder from signed Fedora packages, for the
# release build-and-publish.sh chose. Every stage that runs dnf starts from it.

# build-and-publish.sh verifies the build provenance of bootc's release archives before it builds any
# stage, and tags this stage localhost/bootc-rpm, so the fedora-compose and sealing-tools stages
# take one RPM.
FROM localhost/fedora-builder AS bootc-rpm
COPY bootc-*.tar.zstd rebuild-rpm.sh bootc/build.sh /
RUN bash /build.sh


# build-and-publish.sh copies this stage's source RPMs into fedora-source-rpms/ and looks each one's
# rebuild up in the cache by the source RPM's SHA-256.
FROM localhost/fedora-builder AS fedora-source-rpms
ARG build_fedora_release
COPY fedora/rebuilt/ /rebuilt/
COPY fedora/download-source-rpms.sh fedora/verify-source-rpm.sh /
RUN bash /download-source-rpms.sh "$build_fedora_release"


# build-and-publish.sh builds this stage once for each source RPM whose rebuild the cache lacks, so
# each package builds in a container of its own, and copies its output into fedora-rpms/.
FROM localhost/fedora-builder AS fedora-rpms
ARG source_rpm
COPY fedora/rebuilt/ /rebuilt/
COPY fedora-source-rpms/$source_rpm fetch-url.sh rebuild-rpm.sh fedora/rebuild-packages.sh /
RUN bash /rebuild-packages.sh


FROM localhost/fedora-builder AS fedora-compose
COPY fedora/rebuilt.repo /etc/yum.repos.d/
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
# grep fails the step on any file whose formatting differs and prints its path.
FROM localhost/fedora-builder AS commands-compile
COPY --from=go-release /go /go
COPY commands/ /commands/
WORKDIR /commands
RUN export PATH=/go/bin:$PATH GOTOOLCHAIN=local CGO_ENABLED=0 && ! gofmt -l . | grep . && go vet ./... && go test ./... && go build -trimpath -o /usr/local/bin/ ./script-utils ./vm-boot ./vm-setup


# build-and-publish.sh copies the build instance's clones of the projects' CodeCommit repositories to
# project-sources/, and a test instance runs their checks.
FROM localhost/fedora-builder AS projects-compile
COPY --from=go-release /go /go
ARG project
COPY project-sources/$project/ /project-sources/$project/
COPY compile-projects.sh /
RUN bash /compile-projects.sh


# fetch-release.sh takes tailscaled and tailscale from Tailscale's newest stable release, which it
# accepts only under Tailscale's signature.
FROM localhost/fedora-builder AS tailscale-release
COPY --from=commands-compile /usr/local/bin/script-utils /usr/local/bin/
COPY fetch-url.sh tailscale/fetch-release.sh tailscale/distsign-roots.pem /
RUN bash /fetch-release.sh


# build.sh compiles Caddy from the signed release tag caddy_tag, fails unless the binary equals the release
# binary, and lists Caddy's system calls with confined's generator, built with the go-release stage's Go.
FROM localhost/fedora-builder AS caddy-compile
ARG caddy_tag
COPY --from=go-release /go /go-release
COPY project-sources/confined/generator/ /confined-generator/
COPY fetch-url.sh install-go.sh google-linux-signing-key.pub caddy/build.sh caddy/allowed_signers /
RUN bash /build.sh "$caddy_tag"


# build-and-publish.sh builds this stage as its own image and runs seal.sh in it, without a network,
# around each signature that KMS makes. The UKI's composefs digest depends on the bootc that computes
# it, so the stage replaces the builder's bootc, which rpm-ostree requires, with the image's.
FROM localhost/fedora-builder AS sealing-tools
COPY --from=localhost/bootc-rpm /rebuilt-rpms/ /rebuilt-rpms/
RUN dnf install -y --setopt=install_weak_deps=False systemd-ukify systemd-boot-unsigned pesign nss-tools sbsigntools binutils openssl /rebuilt-rpms/bootc-*.rpm
COPY seal.sh /seal.sh


# build-vm-resources.sh builds the vm-resources-binary stage as its own target and writes the
# binary out of it. go.sum pins every module, and the checksum database checks each module the compile downloads.
FROM registry.access.redhat.com/ubi10/go-toolset:latest AS vm-resources-compile
# The tests read settings.json, infrastructure.yaml, and the registry policy from beside the module, as
# in the checkout, and go.mod's replace finds commands/ beside it. The image's GOPATH lies in its source
# directory, where ./... would read it.
COPY --chown=1001:0 vm-resource-commands/ /opt/app-root/src/vm-resource-commands/
COPY --chown=1001:0 commands/ /opt/app-root/src/commands/
COPY --chown=1001:0 settings.json infrastructure.yaml /opt/app-root/src/
COPY --chown=1001:0 containers/policy.json /opt/app-root/src/containers/
WORKDIR /opt/app-root/src/vm-resource-commands
ENV GOPATH=/tmp/go
RUN ! gofmt -l . | grep . && go vet ./... && go test ./... && CGO_ENABLED=0 go build -mod=readonly -trimpath -o /tmp/vm-resources ./cmd/vm-resources

FROM scratch AS vm-resources-binary
COPY --from=vm-resources-compile /tmp/vm-resources /


# selinux-policy-devel's Makefile's default target compiles every .te in /selinux, and the rootfs
# stage and vm-setup take every .pp it makes.
FROM localhost/fedora-builder AS selinux-modules
RUN dnf install -y --setopt=install_weak_deps=False selinux-policy-devel
COPY *.te *.fc */*.te */*.fc /selinux/
RUN make -C /selinux -f /usr/share/selinux/devel/Makefile


# The blocklist refuses every module of the composed kernel that no modules-load.d module needs. It
# installs in /etc/modprobe.d, which dracut's hostonly=no leaves out of the initramfs, whose own
# udev and bootc modules load modules outside modules-load.d's list.
FROM localhost/fedora-base AS module-blocklist
COPY --from=commands-compile /usr/local/bin/script-utils /usr/local/bin/
COPY modules-load.d/ /modules-load.d/
RUN script-utils module-blocklist /usr/lib/modules/* /modules-load.d > /unused-modules.conf


# confined's generator replaces each generate table of confined.json with the settings it derives from the
# sources this build compiles, and the build fails when it cannot derive one.
FROM localhost/fedora-builder AS confined-configuration
COPY --from=go-release /go /go
COPY project-sources/ /sources/project-sources/
COPY commands/ /sources/commands/
COPY caddy-binary/caddy-system-calls.list /sources/caddy-binary/
COPY confined.json /sources/
RUN export PATH=/go/bin:$PATH GOTOOLCHAIN=local CGO_ENABLED=0 && go -C /sources/project-sources/confined/generator build -o /generator/ ./go-system-calls ./allowed-system-calls ./go-accesses ./generate-configuration \
    && GOFLAGS=-trimpath GOPROXY=off /generator/generate-configuration /sources/confined.json > /confined.json


FROM localhost/fedora-base AS rootfs

COPY --chown=0:0 caddy-binary/caddy /usr/libexec/
COPY --chown=0:0 project-binaries/ /usr/libexec/
COPY --chown=0:0 --from=tailscale-release /tailscale/ /usr/bin/
COPY --chown=0:0 --from=commands-compile /usr/local/bin/script-utils /opt/scripts/
COPY --chown=0:0 --from=commands-compile /usr/local/bin/vm-setup /opt/scripts/
COPY --chown=0:0 --from=commands-compile /usr/local/bin/vm-boot /usr/libexec/
COPY --chown=0:0 site/ /usr/share/site/
COPY --chown=0:0 sealed/systemd-boot/signed/ /usr/lib/systemd/boot/efi/
COPY --chown=0:0 --from=selinux-modules /selinux/*.pp /usr/share/selinux/packages/bootc-sealed-vm/

COPY var/50-var.conf        /usr/lib/repart.d/50-var.conf
COPY setup-root-conf.toml   /usr/lib/composefs/setup-root-conf.toml
COPY kernel-arguments.toml /usr/lib/bootc/kargs.d/kernel-arguments.toml
COPY modules-load.d/ /usr/lib/modules-load.d/
COPY --chown=0:0 --from=module-blocklist /unused-modules.conf /etc/modprobe.d/unused-modules.conf
COPY caddy/Caddyfile        /etc/caddy/Caddyfile
COPY --chown=0:0 --from=confined-configuration /confined.json /etc/confined.json
COPY nftables.conf          /etc/sysconfig/nftables.conf
COPY containers/policy.json /etc/containers/policy.json
COPY image.pub              /etc/pki/containers/image.pub
COPY containers/sigstore-attachments.yaml /etc/containers/registries.d/sigstore-attachments.yaml
COPY containers/sigpolicy.toml /usr/lib/bootc/install/sigpolicy.toml
COPY scripts/ /opt/scripts/

RUN chmod +x /opt/scripts/* && /opt/scripts/vm-setup image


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
