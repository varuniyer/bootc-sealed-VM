// Command generate-confined-configuration runs in the confined-configuration stage. It builds confined's generator
// and writes to /confined.json the configuration that the generator derives from /sources.
package main

import (
	"errors"
	"os"
	"os/exec"

	"commands/execute"
)

const (
	sources            = "/sources"
	generatorDirectory = "/generator"
	goDirectory        = "/go/bin"
)

func generate() (err error) {
	environment := append(os.Environ(), "PATH="+goDirectory+":"+os.Getenv("PATH"), "GOTOOLCHAIN=local", "CGO_ENABLED=0")
	build := exec.Command(goDirectory+"/go", "-C", sources+"/project-sources/confined/generator", "build", "-o", generatorDirectory+"/",
		"./go-system-calls", "./allowed-system-calls", "./go-accesses", "./generate-configuration")
	build.Env = environment
	if err := execute.Run(build); err != nil {
		return err
	}
	generated, err := os.Create("/confined.json")
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, generated.Close()) }()
	configuration := exec.Command(generatorDirectory+"/generate-configuration", sources+"/confined.json")
	configuration.Env, configuration.Stdout = append(environment, "GOFLAGS=-trimpath", "GOPROXY=off"), generated
	return execute.Run(configuration)
}

func main() {
	if err := generate(); err != nil {
		os.Stderr.WriteString("generate-confined-configuration: " + err.Error() + "\n")
		os.Exit(1)
	}
}
