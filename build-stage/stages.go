package main

import (
	"errors"
	"path/filepath"
)

const cgoDisabled = "CGO_ENABLED=0"

// sourceBuilderName names the stage that -source-builder replaces.
const sourceBuilderName = "source-builder"

// sourceBuilderPath is the source-builder stage's PATH, which a fetched tree of it takes too.
const sourceBuilderPath = "/usr/local/bin:/usr/sbin:/usr/bin"

// goEnvironment puts the Go of /go first on the PATH, uses only that local toolchain, and compiles static binaries.
var goEnvironment = []string{"PATH=/go/bin:/usr/local/bin:/usr/sbin:/usr/bin", "GOTOOLCHAIN=local", cgoDisabled}

// The declared stages build the image of sealed-Go-Linux, and the command line names them.
var stages []*stage

func declare(declared *stage) *stage {
	stages = append(stages, declared)
	return declared
}

var goToolset = declare(&stage{name: "go-toolset", base: &baseImage{"registry.access.redhat.com/ubi10/go-toolset:latest", "containers/SIGSTORE-redhat-release3"}})

var goRelease = declare(&stage{name: "go-release", steps: func(r *stageRoot) {
	r.from(goToolset)
	r.copy("/commands/", "commands/")
	r.copy("/", "google-linux-signing-key.pub", "go-version")
	r.run("dnf", "install", "-y", "--setopt=install_weak_deps=False", "gnupg2")
	r.run("go", "-C", "/commands", "run", "./install-go", "/go-version", "/google-linux-signing-key.pub")
}})

var toolchainCompile = declare(&stage{name: "toolchain-compile", steps: func(r *stageRoot) {
	r.from(goRelease)
	r.copy("/commands/", "commands/")
	r.changeDirectory("/commands")
	r.setEnvironment(goEnvironment...)
	r.run("go", "build", "-trimpath", "-o", "/usr/local/bin/", "./build-toolchain")
}})

var toolchainBootstrap = declare(&stage{name: "toolchain-bootstrap", steps: func(r *stageRoot) {
	r.from(goToolset)
	r.run("dnf", "install", "-y", "--setopt=install_weak_deps=False", "gnupg2", "xz", "diffutils")
}})

var toolchain = declare(&stage{name: "toolchain", argumentNames: []string{"jobs"}, steps: func(r *stageRoot) {
	r.from(toolchainBootstrap)
	r.copyFrom(toolchainCompile, "/usr/local/bin/", "/usr/local/bin/build-toolchain")
	r.copy("/signing-keys/", "signing-keys/")
	r.run("build-toolchain", "cross", "/signing-keys", "/toolchain/sources", "/sysroot", "/toolchain/work")
}})

var caCertificates = declare(&stage{name: "ca-certificates", steps: func(r *stageRoot) {
	r.from(goRelease)
	r.copy("/ca-bundle/", "ca-bundle/")
	r.changeDirectory("/ca-bundle")
	r.setEnvironment(goEnvironment...)
	r.run("go", "get", "golang.org/x/crypto/x509roots/fallback@latest")
	r.run("go", "run", ".", "/ca-certificates.crt")
}})

var sourceBuilder = declare(&stage{name: sourceBuilderName, argumentNames: []string{"jobs"}, steps: func(r *stageRoot) {
	r.copyFrom(toolchain, "/", "/sysroot/")
	r.copyFrom(toolchainCompile, "/usr/local/bin/", "/usr/local/bin/build-toolchain")
	r.copyFrom(caCertificates, "/etc/ssl/certs/", "/ca-certificates.crt")
	r.setEnvironment("PATH=" + sourceBuilderPath)
	// The command reads the toolchain stage's sources in place.
	r.step(func() error {
		directory, _, err := r.assemble(toolchain)
		r.binds = append(r.binds, bind{Source: filepath.Join(rootfsDirectory(directory), "/toolchain/sources"), Target: "/toolchain/sources"})
		return err
	})
	r.run("build-toolchain", "native", "/toolchain/sources", "/toolchain/work")
}})

var commandsCompile = declare(&stage{name: "commands-compile", steps: func(r *stageRoot) {
	r.from(sourceBuilder)
	r.copyFrom(goRelease, "/go", "/go")
	r.copy("/commands/", "commands/")
	r.copy("/containers/", "containers/sigstore-attachments.yaml")
	r.changeDirectory("/commands")
	r.setEnvironment(goEnvironment...)
	r.run("go", "vet", "./...")
	r.run("go", "test", "./...")
	r.run("go", "build", "-trimpath", "-o", "/usr/local/bin/", "./build-kernel", "./build-site", "./compile-caddy",
		"./compile-projects", "./compile-selinux-policy", "./fetch-llvm", "./fetch-tailscale-release",
		"./generate-confined-configuration", "./make-image-data", "./vm-boot", "./vm-setup")
}})

var _ = declare(&stage{name: "projects-compile", argumentNames: []string{"project"}, steps: func(r *stageRoot) {
	r.from(sourceBuilder)
	r.copyFrom(goRelease, "/go", "/go")
	project, ok := r.arguments["project"]
	r.step(func() error {
		if !ok {
			return errors.New("The stage needs the argument project.")
		}
		return nil
	})
	sources := "project-sources/" + project + "/"
	r.copy("/"+sources, sources)
	r.copyFrom(commandsCompile, "/usr/local/bin/", "/usr/local/bin/compile-projects")
	r.run("compile-projects")
}})

var tailscaleRelease = declare(&stage{name: "tailscale-release", steps: func(r *stageRoot) {
	r.from(sourceBuilder)
	r.copyFrom(commandsCompile, "/usr/local/bin/", "/usr/local/bin/fetch-tailscale-release")
	r.copy("/", "tailscale/distsign-roots.pem")
	r.run("fetch-tailscale-release")
}})

var siteCompile = declare(&stage{name: "site-compile", steps: func(r *stageRoot) {
	r.from(goRelease)
	r.run("dnf", "install", "-y", "--setopt=install_weak_deps=False", "xz")
	r.copyFrom(commandsCompile, "/usr/local/bin/", "/usr/local/bin/build-site")
	r.copy("/signing-keys/", "signing-keys/texlive.asc")
	r.copy("/website/", "website/")
	r.setEnvironment(goEnvironment...)
	r.setEnvironment("GOBIN=/usr/local/bin", "GOSUMDB=sum.golang.org")
	r.run("go", "install", "github.com/gohugoio/hugo@latest")
	r.changeDirectory("/website")
	r.run("build-site", "/signing-keys/texlive.asc", "/site")
}})

var _ = declare(&stage{name: "site", steps: func(r *stageRoot) {
	r.copyFrom(siteCompile, "/", "/site/")
}})

var _ = declare(&stage{name: "caddy-compile", argumentNames: []string{"caddy_tag"}, steps: func(r *stageRoot) {
	r.from(sourceBuilder)
	// compile-caddy runs the release's Go from /go-release.
	r.copyFrom(goRelease, "/go-release", "/go")
	r.copy("/confined-generator/", "project-sources/confined/generator/")
	r.copyFrom(commandsCompile, "/usr/local/bin/", "/usr/local/bin/compile-caddy")
	r.copy("/", "google-linux-signing-key.pub", "caddy/allowed_signers")
	r.run("compile-caddy")
}})

var kernelToolchain = declare(&stage{name: "kernel-toolchain", argumentNames: []string{"llvm_version"}, steps: func(r *stageRoot) {
	r.from(sourceBuilder)
	r.copyFrom(commandsCompile, "/usr/local/bin/", "/usr/local/bin/fetch-llvm")
	r.copy("/signing-keys/", "signing-keys/llvm.asc")
	r.run("fetch-llvm")
}})

var _ = declare(&stage{name: "kernel", argumentNames: []string{"kernel_version", "llvm_version"}, steps: func(r *stageRoot) {
	r.from(kernelToolchain)
	r.copyFrom(commandsCompile, "/usr/local/bin/", "/usr/local/bin/build-kernel")
	r.copy("/kernel/", "kernel/config-fragment")
	r.copy("/signing-keys/", "signing-keys/linux.asc")
	r.run("build-kernel")
}})

var _ = declare(&stage{name: "release-tools", steps: func(r *stageRoot) {
	r.from(sourceBuilder)
	r.copy("/usr/local/bin/", "project-binaries/erofs-verity-image")
}})

var vmResourcesCompile = declare(&stage{name: "vm-resources-compile", steps: func(r *stageRoot) {
	r.from(goToolset)
	// The Go image's own user, whose home holds the sources.
	user := 1001
	r.user = &user
	r.giveTo(user)
	r.copy("/opt/app-root/src/vm-resource-commands/", "vm-resource-commands/")
	r.copy("/opt/app-root/src/commands/", "commands/")
	r.copy("/opt/app-root/src/", "settings.json", "infrastructure.yaml")
	r.changeDirectory("/opt/app-root/src/vm-resource-commands")
	r.setEnvironment("GOPATH=/tmp/go", cgoDisabled, "HOME=/tmp")
	r.run("go", "vet", "./...")
	r.run("go", "test", "./...")
	r.run("go", "build", "-mod=readonly", "-trimpath", "-o", "/tmp/vm-resources", "./cmd/vm-resources")
}})

var _ = declare(&stage{name: "vm-resources-binary", steps: func(r *stageRoot) {
	r.copyFrom(vmResourcesCompile, "/", "/tmp/vm-resources")
}})

var selinuxPolicy = declare(&stage{name: "selinux-policy", argumentNames: []string{"refpolicy_version", "selinux_version"}, steps: func(r *stageRoot) {
	r.from(sourceBuilder)
	r.copyFrom(commandsCompile, "/usr/local/bin/", "/usr/local/bin/compile-selinux-policy")
	r.copy("/selinux/", "selinux/")
	r.copy("/signing-keys/", "signing-keys/selinux.asc", "signing-keys/refpolicy.asc")
	r.run("compile-selinux-policy")
	r.copyFrom(goRelease, "/go", "/go")
	r.copy("/commands/", "commands/")
	r.copy("/etc/selinux/config", "etc/selinux/config")
	r.run("ln", "-s", "/selinux-policy/etc/selinux/refpolicy", "/etc/selinux/refpolicy")
	r.changeDirectory("/commands")
	r.setEnvironment(goEnvironment...)
	r.setEnvironment("REQUIRE_LIBSELINUX_TEST=1")
	r.run("go", "test", "./vm-setup")
}})

var imageData = declare(&stage{name: "image-data", steps: func(r *stageRoot) {
	r.from(sourceBuilder)
	r.copyFrom(commandsCompile, "/usr/local/bin/", "/usr/local/bin/make-image-data")
	r.run("make-image-data")
}})

var confinedConfiguration = declare(&stage{name: "confined-configuration", steps: func(r *stageRoot) {
	r.from(sourceBuilder)
	r.copyFrom(goRelease, "/go", "/go")
	r.copy("/sources/project-sources/", "project-sources/")
	r.copy("/sources/commands/", "commands/")
	r.copy("/sources/caddy-binary/", "caddy-binary/caddy-system-calls.list")
	r.copy("/sources/", "confined.json", "settings.json")
	r.copyFrom(commandsCompile, "/usr/local/bin/", "/usr/local/bin/generate-confined-configuration")
	r.run("generate-confined-configuration")
}})

var _ = declare(&stage{name: "rootfs", steps: func(r *stageRoot) {
	r.giveTo(0)
	r.copyFrom(imageData, "/", "/image/")
	r.copyFrom(selinuxPolicy, "/", "/selinux-policy/")
	r.copyFrom(caCertificates, "/etc/ssl/certs/", "/ca-certificates.crt")
	r.copy("/etc/", "etc/")
	r.copy("/usr/libexec/", "caddy-binary/caddy")
	r.copy("/usr/libexec/", "project-binaries/")
	r.copyFrom(tailscaleRelease, "/usr/bin/", "/tailscale/")
	r.copyFrom(commandsCompile, "/usr/libexec/", "/usr/local/bin/vm-boot", "/usr/local/bin/vm-setup")
	r.copy("/usr/lib/modules/", "kernel-modules/")
	r.copy("/usr/share/site/", "site/")
	r.copy("/usr/lib/modules-load.d/", "modules-load.d/")
	r.copy("/etc/caddy/Caddyfile", "caddy/Caddyfile")
	r.copyFrom(confinedConfiguration, "/etc/confined.json", "/confined.json")
	r.copy("/etc/erofs-verity-image/", "erofs-verity-image/")
	r.disconnected = true
	r.run("/usr/libexec/vm-setup", "image")
}})
