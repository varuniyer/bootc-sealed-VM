// Command compile-caddy compiles Caddy from the signed release tag that caddy_tag names, and writes it to /build.
// It fails unless the binary equals the release binary. It also lists the binary's system calls.
package main

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"

	"commands/execute"
	"commands/fetch"
	"commands/golang"
)

const (
	checkout        = "/caddy"
	goTags          = "/go-tags"
	caddyRepository = "https://github.com/caddyserver/caddy"
	// buildModule names the directory, inside the checkout, of the module that the compile builds.
	buildModule        = "caddy-build"
	generatorDirectory = "/tmp/generator/"
	releaseDirectory   = "/release"
	buildDirectory     = "/build"
	caddyModule        = "github.com/caddyserver/caddy/v2"
	buildTags          = "nobadger,nomysql,nopgx"
	// stageGo is the go command of the go-release stage.
	stageGo = "/go-release/bin/go"
)

func git(arguments ...string) *exec.Cmd { return exec.Command("git", arguments...) }

// acceptedGoVersions returns the Go releases that the tag's date admits, from for-each-ref's lines of Go's release
// tags, each a commit time and a name, in version order: the newest at tagTime, and the one before it while the
// newest was under 24 hours old.
func acceptedGoVersions(tags string, tagTime int64) []string {
	var releases []string
	var preceding []string
	var newestTime int64
	for _, line := range strings.Split(strings.TrimSuffix(tags, "\n"), "\n") {
		fields := strings.Fields(line)
		if len(fields) != 2 {
			preceding = nil
			continue
		}
		if committed, err := strconv.ParseInt(fields[0], 10, 64); err == nil && committed <= tagTime {
			releases, newestTime = append([]string{fields[1]}, preceding...), committed
		}
		preceding = []string{fields[1]}
	}
	if len(releases) > 0 && tagTime-newestTime >= 24*60*60 {
		return releases[:1]
	}
	return releases
}

func compile(tag string) error {
	if err := execute.Run(git("clone", "-q", "--depth", "1", "--branch", tag, caddyRepository, checkout)); err != nil {
		return err
	}
	// allowed_signers holds the SSH keys Caddy's maintainers sign release tags with.
	if err := execute.Run(git("-C", checkout, "-c", "gpg.ssh.allowedSignersFile=/allowed_signers", "verify-tag", tag)); err != nil {
		return err
	}
	if err := os.Mkdir(releaseDirectory, 0o755); err != nil {
		return err
	}
	archive := releaseDirectory + "/caddy.tar.gz"
	if err := fetch.File(caddyRepository+"/releases/download/"+tag+"/caddy_"+strings.TrimPrefix(tag, "v")+"_linux_arm64.tar.gz", archive); err != nil {
		return err
	}
	if err := execute.Run(exec.Command("tar", "-xzf", archive, "-C", releaseDirectory, "caddy")); err != nil {
		return err
	}
	releaseBinary := releaseDirectory + "/caddy"
	answer, err := execute.Output(exec.Command(stageGo, "version", releaseBinary))
	if err != nil {
		return err
	}
	fields := strings.Split(strings.TrimRight(answer, "\n"), " ")
	if len(fields) < 2 || fields[1] == "" {
		return errors.New("go version must name the Go release of " + releaseBinary)
	}
	goVersion := fields[1]
	// Caddy's release workflow takes Go from a list that gains each Go release up to 21 h 31 min late (read 2026-12-07).
	// Caddy's release binary can therefore name an older release than the newest.
	dated, err := execute.Output(git("-C", checkout, "for-each-ref", "--format=%(taggerdate:unix)", "refs/tags/"+tag))
	if err != nil {
		return err
	}
	tagTime, err := strconv.ParseInt(strings.TrimRight(dated, "\n"), 10, 64)
	if err != nil {
		return fmt.Errorf("%s must hold a tag date: %w", tag, err)
	}
	if err := execute.Run(git("init", "-q", goTags)); err != nil {
		return err
	}
	refs := "refs/tags/" + goVersion + ".*"
	if dot := strings.LastIndex(goVersion, "."); dot >= 0 {
		refs = "refs/tags/" + goVersion[:dot] + ".*"
	}
	if err := execute.Run(git("-C", goTags, "fetch", "-q", "--depth", "1", "--no-tags", "--filter=tree:0", "https://go.googlesource.com/go", refs+":"+refs)); err != nil {
		return err
	}
	tags, err := execute.Output(git("-C", goTags, "for-each-ref", "--sort=version:refname", "--format=%(committerdate:unix) %(refname:short)"))
	if err != nil {
		return err
	}
	if accepted := acceptedGoVersions(tags, tagTime); !slices.Contains(accepted, goVersion) {
		return fmt.Errorf("%s names %s, and the date of its tag admits only %s", tag, goVersion, strings.Join(accepted, " and "))
	}
	// The compiler that built the release is the one that reproduces its binary, so the compile runs upstream's Go of
	// the release's version, which golang.Install accepts only under Google's signature.
	if err := golang.Install(goVersion, "/google-linux-signing-key.pub"); err != nil {
		return err
	}
	environment := append(os.Environ(), "PATH=/go/bin:"+os.Getenv("PATH"), "CGO_ENABLED=0", "GOTOOLCHAIN=local")
	// Caddy's release builds a module that requires Caddy at the tag, inside the checkout, which stamps the commit
	// into the binary. Caddy's .gitignore lists caddy-build, so Go stamps the checkout as unmodified.
	moduleDirectory := checkout + "/" + buildModule
	if err := os.Mkdir(moduleDirectory, 0o755); err != nil {
		return err
	}
	inModule := func(program string, arguments ...string) *exec.Cmd {
		command := exec.Command(program, arguments...)
		command.Dir, command.Env = moduleDirectory, environment
		return command
	}
	goTool := func(arguments ...string) *exec.Cmd { return inModule("/go/bin/go", arguments...) }
	mainSource, err := os.ReadFile(checkout + "/cmd/caddy/main.go")
	if err != nil {
		return err
	}
	if err := os.WriteFile(moduleDirectory+"/main.go", mainSource, 0o644); err != nil {
		return err
	}
	for _, command := range []*exec.Cmd{
		goTool("mod", "init", "caddy"),
		goTool("mod", "edit", "-require="+caddyModule+"@"+tag),
		goTool("mod", "tidy"),
	} {
		if err := execute.Run(command); err != nil {
			return err
		}
	}
	// The module proxy's copy of Caddy must equal the signed checkout, and the tag's go.sum must pin every other
	// module the compile takes.
	proxyCopy, err := execute.Output(goTool("list", "-m", "-f", "{{.Dir}}", caddyModule))
	if err != nil {
		return err
	}
	if err := execute.Run(exec.Command("diff", "-r", "--exclude=.git", "--exclude="+buildModule, checkout, strings.TrimRight(proxyCopy, "\n"))); err != nil {
		return err
	}
	if err := checkModuleSums(checkout+"/go.sum", moduleDirectory+"/go.sum", tag); err != nil {
		return err
	}
	binary := buildDirectory + "/caddy"
	if err := execute.Run(goTool("build", "-trimpath", "-mod=readonly", "-ldflags", "-s -w", "-tags", buildTags, "-o", binary)); err != nil {
		return err
	}
	built, builtError := os.ReadFile(binary)
	released, releasedError := os.ReadFile(releaseBinary)
	if err := errors.Join(builtError, releasedError); err != nil {
		return err
	}
	if !bytes.Equal(built, released) {
		return errors.New(binary + " differs from the release binary")
	}
	// The newest Go builds confined's generator, whose modules can require a newer Go than Caddy's release, and the
	// generator reads Caddy under the Go and the tags of its compile.
	if err := execute.Run(inModule(stageGo, "-C", "/confined-generator", "build", "-o", generatorDirectory, "./go-system-calls")); err != nil {
		return err
	}
	list, err := os.Create(buildDirectory + "/caddy-system-calls.list")
	if err != nil {
		return err
	}
	defer list.Close()
	systemCalls := inModule(generatorDirectory+"go-system-calls", ".")
	systemCalls.Env = append(environment, "GOFLAGS=-trimpath -tags="+buildTags)
	systemCalls.Stdout = list
	return execute.Run(systemCalls)
}

// checkModuleSums fails when the compile's go.sum holds a line that the tag's go.sum lacks, apart from Caddy's own.
func checkModuleSums(tagSums, compileSums, tag string) error {
	pinned, err := os.ReadFile(tagSums)
	if err != nil {
		return err
	}
	taken, err := os.ReadFile(compileSums)
	if err != nil {
		return err
	}
	lines := strings.Split(string(pinned), "\n")
	var unpinned []string
	for _, line := range strings.Split(strings.TrimSuffix(string(taken), "\n"), "\n") {
		if !slices.Contains(lines, line) && !strings.HasPrefix(line, caddyModule+" "+tag) {
			unpinned = append(unpinned, line)
		}
	}
	if len(unpinned) > 0 {
		return errors.New("the tag's go.sum lacks:\n" + strings.Join(unpinned, "\n"))
	}
	return nil
}

func main() {
	err := errors.New("caddy_tag must name a tag")
	if tag := os.Getenv("caddy_tag"); tag != "" {
		err = compile(tag)
	}
	if err != nil {
		os.Stderr.WriteString("compile-caddy: " + err.Error() + "\n")
		os.Exit(1)
	}
}
