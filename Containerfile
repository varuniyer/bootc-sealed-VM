# publish-builder publishes the source-builder stage's image, which build-image pulls as localhost/source-builder.
# Every RUN uses exec form.

# The toolchain stage's bootstrap is the one input of its compile that upstream's source leaves unstated.
ARG bootstrap=toolchain-bootstrap

# The go-release, toolchain-bootstrap, and vm-resources-compile stages start from Red Hat's UBI Go image.
ARG go_toolset=registry.access.redhat.com/ubi10/go-toolset:latest

# The other stages that compile take this stage's Go, which install-go accepts only under Google's signature. Each
# instance's user data verifies the signature on Red Hat's image, whose Go runs install-go, and builds this stage.
FROM ${go_toolset} AS go-release
USER 0
COPY commands/ /commands/
COPY google-linux-signing-key.pub go-version /
RUN ["dnf", "install", "-y", "--setopt=install_weak_deps=False", "gnupg2"]
RUN ["go", "-C", "/commands", "run", "./install-go", "/go-version", "/google-linux-signing-key.pub"]

FROM go-release AS toolchain-compile
COPY commands/ /commands/
WORKDIR /commands
ENV PATH=/go/bin:/usr/sbin:/usr/bin GOTOOLCHAIN=local CGO_ENABLED=0
RUN ["go", "build", "-trimpath", "-o", "/usr/local/bin/", "./build-toolchain"]

# --build-arg bootstrap names another image that holds gcc, g++, make, gawk, m4, python3, perl, git, gpg, gpgv, xz,
# rpm, and the GNU base tools.
FROM ${go_toolset} AS toolchain-bootstrap
USER 0
RUN ["dnf", "install", "-y", "--setopt=install_weak_deps=False", "gcc", "gcc-c++", "make", "gawk", "m4", "python3", "perl-interpreter", "git-core", "diffutils", "findutils", "patch", "sed", "grep", "tar", "xz", "gzip", "gnupg2"]

# The jobs build argument sets the number of compilers that run at once, otherwise one for each CPU.
# "build-toolchain cross" takes every source only under its signature and builds, with a cross compiler that the
# bootstrap builds, a root holding the compiler, the C library, and the GNU base tools.
FROM ${bootstrap} AS toolchain
COPY --from=toolchain-compile /usr/local/bin/build-toolchain /usr/local/bin/
COPY signing-keys/ /signing-keys/
ARG jobs
RUN ["build-toolchain", "cross", "/signing-keys", "/toolchain/sources", "/sysroot", "/toolchain/work"]

# The image's CA certificates come from golang.org/x/crypto's copy of Mozilla's trust store, at its latest version,
# which the Go checksum database authenticates.
FROM go-release AS ca-certificates
COPY ca-bundle/ /ca-bundle/
WORKDIR /ca-bundle
ENV PATH=/go/bin:/usr/sbin:/usr/bin GOTOOLCHAIN=local CGO_ENABLED=0
RUN ["go", "get", "golang.org/x/crypto/x509roots/fallback@latest"]
RUN ["go", "run", ".", "/ca-certificates.crt"]

# "build-toolchain native" builds the rest of the tools in that root, with its own compiler.
FROM scratch AS source-builder
COPY --from=toolchain /sysroot/ /
COPY --from=toolchain-compile /usr/local/bin/build-toolchain /usr/local/bin/
COPY --from=ca-certificates /ca-certificates.crt /etc/ssl/certs/
ENV PATH=/usr/local/bin:/usr/sbin:/usr/bin
ARG jobs
RUN --mount=type=bind,from=toolchain,source=/toolchain/sources,target=/toolchain/sources ["build-toolchain", "native", "/toolchain/sources", "/toolchain/work"]

# The module imports only Go's standard library. Its tests include one that fails on any file that gofmt would change,
# and build-image's tests read containers/ from beside the module, as in the checkout.
FROM localhost/source-builder AS commands-compile
COPY --from=go-release /go /go
COPY commands/ /commands/
COPY containers/sigstore-attachments.yaml /containers/
WORKDIR /commands
ENV PATH=/go/bin:/usr/local/bin:/usr/sbin:/usr/bin GOTOOLCHAIN=local CGO_ENABLED=0
RUN ["go", "vet", "./..."]
RUN ["go", "test", "./..."]
RUN ["go", "build", "-trimpath", "-o", "/usr/local/bin/", "./build-kernel", "./build-site", "./compile-caddy", "./compile-projects", "./compile-selinux-policy", "./fetch-llvm", "./fetch-tailscale-release", "./generate-confined-configuration", "./make-image-data", "./vm-boot", "./vm-setup"]

# build-image copies the build instance's clones of the projects' CodeCommit repositories to
# project-sources/, and a test instance runs their checks.
FROM localhost/source-builder AS projects-compile
COPY --from=go-release /go /go
ARG project
COPY project-sources/$project/ /project-sources/$project/
COPY --from=commands-compile /usr/local/bin/compile-projects /usr/local/bin/
RUN ["compile-projects"]

# fetch-tailscale-release takes tailscaled and tailscale from Tailscale's newest stable release, which it
# accepts only under Tailscale's signature.
FROM localhost/source-builder AS tailscale-release
COPY --from=commands-compile /usr/local/bin/fetch-tailscale-release /usr/local/bin/
COPY tailscale/distsign-roots.pem /
RUN ["fetch-tailscale-release"]

# The site comes from main in the website's CodeCommit repository, which build-image copies to website/. Hugo
# comes from its Go module's newest release, which the Go checksum database authenticates.
FROM go-release AS site-compile
RUN ["dnf", "install", "-y", "--setopt=install_weak_deps=False", "brotli", "perl", "tar", "xz"]
COPY --from=commands-compile /usr/local/bin/build-site /usr/local/bin/
COPY signing-keys/texlive.asc /signing-keys/
COPY website/ /website/
ENV PATH=/go/bin:/usr/local/bin:/usr/sbin:/usr/bin GOTOOLCHAIN=local CGO_ENABLED=0 GOBIN=/usr/local/bin GOSUMDB=sum.golang.org
RUN ["go", "install", "github.com/gohugoio/hugo@latest"]
WORKDIR /website
RUN ["build-site", "/signing-keys/texlive.asc", "/site"]

FROM scratch AS site
COPY --from=site-compile /site/ /

# compile-caddy compiles Caddy from the signed release tag caddy_tag, fails unless the binary equals the release
# binary, and lists Caddy's system calls with confined's generator, built with the go-release stage's Go.
FROM localhost/source-builder AS caddy-compile
ARG caddy_tag
COPY --from=go-release /go /go-release
COPY project-sources/confined/generator/ /confined-generator/
COPY --from=commands-compile /usr/local/bin/compile-caddy /usr/local/bin/
COPY google-linux-signing-key.pub caddy/allowed_signers /
RUN ["compile-caddy"]

# The kernel is built, and relinked for each release, with kernel.org's LLVM, which fetch-llvm accepts only under its
# builder's signature. gcc supplies the objects that the host programs link with.
FROM localhost/source-builder AS kernel-toolchain
COPY --from=commands-compile /usr/local/bin/fetch-llvm /usr/local/bin/
COPY signing-keys/llvm.asc /signing-keys/
ARG llvm_version
RUN ["fetch-llvm"]

# build-image keeps this stage's /kernel-tree in the RPM bucket. build-kernel takes kernel.org's release only under
# a stable maintainer's signature.
FROM kernel-toolchain AS kernel
COPY --from=commands-compile /usr/local/bin/build-kernel /usr/local/bin/
COPY kernel/config-fragment /kernel/
COPY signing-keys/linux.asc /signing-keys/
ARG kernel_version
RUN ["build-kernel"]

# build-image runs erofs-verity-image in this image, without a network, around each signature that KMS makes.
FROM localhost/source-builder AS release-tools
COPY project-binaries/erofs-verity-image /usr/local/bin/

# build-vm-resources builds the vm-resources-binary stage as its own target and writes the
# binary out of it. go.sum pins every module, and the checksum database checks each module the compile downloads.
FROM ${go_toolset} AS vm-resources-compile
# The tests read settings.json and infrastructure.yaml from beside the module, as in the checkout, and go.mod's replace finds commands/ beside it. The image's GOPATH lies in its source
# directory, where ./... would read it.
COPY --chown=1001:0 vm-resource-commands/ /opt/app-root/src/vm-resource-commands/
COPY --chown=1001:0 commands/ /opt/app-root/src/commands/
COPY --chown=1001:0 settings.json infrastructure.yaml /opt/app-root/src/
WORKDIR /opt/app-root/src/vm-resource-commands
ENV GOPATH=/tmp/go CGO_ENABLED=0
RUN ["go", "vet", "./..."]
RUN ["go", "test", "./..."]
RUN ["go", "build", "-mod=readonly", "-trimpath", "-o", "/tmp/vm-resources", "./cmd/vm-resources"]

FROM scratch AS vm-resources-binary
COPY --from=vm-resources-compile /tmp/vm-resources /

# The policy is the SELinux reference policy with confined's module, compiled by the SELinux release's checkpolicy.
# compile-selinux-policy accepts the policy's release and checkpolicy's only under their signatures.
FROM localhost/source-builder AS selinux-policy
COPY --from=commands-compile /usr/local/bin/compile-selinux-policy /usr/local/bin/
COPY selinux/ /selinux/
COPY signing-keys/selinux.asc signing-keys/refpolicy.asc /signing-keys/
ARG refpolicy_version
ARG selinux_version
RUN ["compile-selinux-policy"]
COPY --from=go-release /go /go
COPY commands/ /commands/
COPY etc/selinux/config /etc/selinux/config
RUN ["ln", "-s", "/selinux-policy/etc/selinux/refpolicy", "/etc/selinux/refpolicy"]
WORKDIR /commands
ENV PATH=/go/bin:/usr/local/bin:/usr/sbin:/usr/bin GOTOOLCHAIN=local CGO_ENABLED=0 REQUIRE_LIBSELINUX_TEST=1
RUN ["go", "test", "./vm-setup"]

# image-data makes the image's directories and, with mke2fs, the empty filesystem that becomes /var.
FROM localhost/source-builder AS image-data
COPY --from=commands-compile /usr/local/bin/make-image-data /usr/local/bin/
RUN ["make-image-data"]

# confined's generator replaces each generate table of confined.json with the settings it derives from the
# sources this build compiles, and the build fails when it cannot derive one.
FROM localhost/source-builder AS confined-configuration
COPY --from=go-release /go /go
COPY project-sources/ /sources/project-sources/
COPY commands/ /sources/commands/
COPY caddy-binary/caddy-system-calls.list /sources/caddy-binary/
COPY confined.json settings.json /sources/
COPY --from=commands-compile /usr/local/bin/generate-confined-configuration /usr/local/bin/
RUN ["generate-confined-configuration"]

# build-image makes the release's image from this stage's tree, which starts empty and holds only data and the programs
# that this build compiles or verifies.
FROM scratch AS rootfs

COPY --chown=0:0 --from=image-data /image/ /
COPY --chown=0:0 --from=selinux-policy /selinux-policy/ /
COPY --chown=0:0 --from=ca-certificates /ca-certificates.crt /etc/ssl/certs/
COPY etc/ /etc/
COPY --chown=0:0 caddy-binary/caddy /usr/libexec/
COPY --chown=0:0 project-binaries/ /usr/libexec/
COPY --chown=0:0 --from=tailscale-release /tailscale/ /usr/bin/
COPY --chown=0:0 --from=commands-compile /usr/local/bin/vm-boot /usr/local/bin/vm-setup /usr/libexec/
COPY --chown=0:0 kernel-modules/ /usr/lib/modules/
COPY --chown=0:0 site/ /usr/share/site/

COPY modules-load.d/ /usr/lib/modules-load.d/
COPY caddy/Caddyfile        /etc/caddy/Caddyfile
COPY --chown=0:0 --from=confined-configuration /confined.json /etc/confined.json
# erofs-verity-image reads the image and PCR keys' public halves and the release bucket's name here.
COPY erofs-verity-image/ /etc/erofs-verity-image/

RUN ["/usr/libexec/vm-setup", "image"]
