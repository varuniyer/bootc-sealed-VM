// Command generate-confined-configuration runs in the confined-configuration stage. It builds confined's generator
// and writes to /confined.json the configuration that the generator derives from /sources, whose confined.json
// it first fills with the values that settings.json gives.
package main

import (
	"errors"
	"os"
	"os/exec"

	"commands"
	"commands/execute"
)

const (
	sources            = "/sources"
	generatorDirectory = "/generator"
)

func generate() (err error) {
	environment := execute.GoEnvironment()
	build := exec.Command(execute.GoDirectory+"/go", "-C", sources+"/project-sources/confined/generator", "build", "-o", generatorDirectory+"/",
		"./go-system-calls", "./allowed-system-calls", "./go-accesses", "./generate-configuration")
	build.Env = environment
	if err := execute.Run(build); err != nil {
		return err
	}
	configurationFile := sources + "/confined.json"
	committed, err := os.ReadFile(configurationFile)
	if err != nil {
		return err
	}
	settings, err := os.ReadFile(sources + "/settings.json")
	if err != nil {
		return err
	}
	filled, ok := commands.FillSettings(string(committed), string(settings))
	if !ok {
		return errors.New("confined.json names a setting that settings.json lacks")
	}
	if err := os.WriteFile(configurationFile, []byte(filled), 0o644); err != nil {
		return err
	}
	generated, err := os.Create("/confined.json")
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, generated.Close()) }()
	configuration := exec.Command(generatorDirectory+"/generate-configuration", configurationFile)
	configuration.Env, configuration.Stdout = append(environment, "GOFLAGS=-trimpath", "GOPROXY=off"), generated
	return execute.Run(configuration)
}

func main() {
	if err := generate(); err != nil {
		os.Stderr.WriteString("generate-confined-configuration: " + err.Error() + "\n")
		os.Exit(1)
	}
}
