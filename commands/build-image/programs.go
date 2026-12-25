package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"commands"
	"commands/fetch"
)

// The compiles of the projects and of Caddy fill these directories.
const (
	projectBinaries = "project-binaries"
	caddyBinary     = "caddy-binary"
)

const caddyRepository = "caddyserver/caddy"

// stageImage returns the name of the image that the Containerfile's stage builds.
func stageImage(target string) string { return "localhost/" + target }

func stage(target string, arguments ...string) error {
	return run(append([]string{"podman", "build", "--layers=false", "--pull=never", "-f", "Containerfile", "--target", target, "-t", stageImage(target)}, append(arguments, ".")...)...)
}

func (b *build) llvmArguments() []string {
	return []string{"--build-arg", "llvm_version=" + b.newest.llvm}
}

func copyFromImage(image, source, destination string) error {
	container, err := capture("podman", "create", "-q", image, "true")
	if err != nil {
		return err
	}
	if err := run("podman", "cp", container+":"+source+"/.", destination); err != nil {
		return err
	}
	return run("podman", "rm", container)
}

// commandSources returns the Go files of the commands/ directories, which shape what a program of theirs builds.
func commandSources(directories ...string) []string {
	var files []string
	for _, directory := range directories {
		matches, _ := filepath.Glob("commands/" + directory + "/*.go")
		files = append(files, matches...)
	}
	return files
}

// buildKernel restores or builds the kernel's tree, from kernel.org's release that the kernel stage checks under a
// stable maintainer's signature, with kernel.org's LLVM, whose signature the kernel-toolchain stage checks.
func (b *build) buildKernel(rpmCache *cache) error {
	if err := os.Mkdir(kernelTreeDirectory, 0o755); err != nil {
		return err
	}
	keyHash, err := fileHash(b.newest.kernel+"\n"+b.newest.llvm+"\n",
		append(commandSources("build-kernel", "fetch-llvm", "kconfig", "signed", "fetch", "execute"),
			"kernel/config-fragment", "signing-keys/linux.asc", "signing-keys/llvm.asc")...)
	if err != nil {
		return err
	}
	fmt.Println("Linux", b.newest.kernel, "builds with LLVM", b.newest.llvm)
	entry := "kernel/" + b.newest.kernel + "/" + keyHash + ".tar"
	if rpmCache.has(entry) {
		return rpmCache.restore(entry, kernelTreeDirectory)
	}
	if err := stage("kernel", append(b.llvmArguments(), "--build-arg", "kernel_version="+b.newest.kernel)...); err != nil {
		return err
	}
	if err := copyFromImage(stageImage("kernel"), "/kernel-tree", kernelTreeDirectory); err != nil {
		return err
	}
	return rpmCache.store(entry, kernelTreeDirectory)
}

// compileProgram leaves the entry's members in destination, and the bucket holding the entry.
func (c *cache) compileProgram(entry, target, buildDirectory, destination string, members []string, arguments ...string) error {
	if c.has(entry) {
		return c.restore(entry, destination, members...)
	}
	if err := stage(target, arguments...); err != nil {
		return err
	}
	if err := os.MkdirAll(buildDirectory, 0o755); err != nil {
		return err
	}
	if err := copyFromImage(stageImage(target), "/build", buildDirectory); err != nil {
		return err
	}
	if err := c.store(entry, buildDirectory); err != nil {
		return err
	}
	if buildDirectory == destination {
		return nil
	}
	return run("cp", "-a", buildDirectory+"/.", destination)
}

// compilePrograms fills project-binaries/ with each project's programs, and caddy-binary/ with Caddy and its
// system call list. A Go program holds its compiler and modules, and go.sum pins the modules, so each project's
// commit, the Go release, and compile-projects' sources make its key.
func (b *build) compilePrograms(rpmCache *cache) error {
	for _, directory := range []string{projectBinaries, caddyBinary} {
		if err := os.Mkdir(directory, 0o755); err != nil {
			return err
		}
	}
	compileHash, err := fileHash("", commandSources("compile-projects", "execute")...)
	if err != nil {
		return err
	}
	for _, clone := range projectClones() {
		project := filepath.Base(clone)
		commit, err := headCommit(clone)
		if err != nil {
			return err
		}
		fmt.Println(project, "is at commit", commit)
		keyHash, err := fileHash(commit + "\n" + b.goVersion + "\n" + compileHash)
		if err != nil {
			return err
		}
		if err := rpmCache.compileProgram("go/"+project+"/"+keyHash+".tar", "projects-compile", "project-builds/"+project, projectBinaries,
			[]string{"./" + project}, "--build-arg", "project="+project); err != nil {
			return err
		}
	}
	// Caddy's release tag fixes its source and the Go release that compile-caddy takes, so the tag, the compile's files,
	// and the generator that derives its system call filter make its key.
	latest, err := fetch.Text("https://api.github.com/repos/" + caddyRepository + "/releases/latest")
	if err != nil {
		return err
	}
	tag, ok := commands.MemberText(latest, "tag_name")
	if !ok {
		return errors.New("GitHub's answer names no latest release of Caddy")
	}
	b.caddyTag = strings.TrimSpace(tag)
	tagObject, err := capture("git", "ls-remote", "https://github.com/"+caddyRepository, "refs/tags/"+b.caddyTag)
	if err != nil {
		return err
	}
	generatorTree, err := capture("git", "-C", projectSourcesDirectory+"/confined", "rev-parse", "HEAD:generator")
	if err != nil {
		return err
	}
	fmt.Println("Caddy's tag object is", tagObject, "and the generator's tree is", generatorTree)
	keyHash, err := fileHash(tagObject+" "+generatorTree+"\n", append(commandSources("compile-caddy", "golang", "signed", "fetch", "execute"), "caddy/allowed_signers", "google-linux-signing-key.pub")...)
	if err != nil {
		return err
	}
	return rpmCache.compileProgram("go/caddy/"+keyHash+".tar", "caddy-compile", caddyBinary, caddyBinary,
		[]string{"./caddy", "./caddy-system-calls.list"}, "--build-arg", "caddy_tag="+b.caddyTag)
}
