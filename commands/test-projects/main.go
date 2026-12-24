// Command test-projects runs each project's check command on a test instance, from commands/.
// Its verdict in the log bucket names the tested sources, and the build of the same run publishes only on a pass.
package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"

	"commands"
	"commands/codecommit"
	"commands/execute"
	"commands/sources"
)

const projectSources = "/root/project-sources"

var checksDirectory = "/root/checks"

// runChecks runs the projects' checks at the same time and prints each one's log. The checks may change their clones,
// so each takes its own copy. A check that reads confined takes its clone as the argument and copies it itself.
func runChecks(ctx context.Context, clones []string) error {
	// A return before the last wait ends the checks that run.
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	results := make([]chan error, len(clones))
	projects, logFiles := make([]string, len(clones)), make([]string, len(clones))
	for i, clone := range clones {
		project := filepath.Base(clone)
		directory := filepath.Join(checksDirectory, project)
		if err := os.MkdirAll(directory, 0o755); err != nil {
			return err
		}
		if err := execute.Run(exec.Command("cp", "-a", clone, directory+"/")); err != nil {
			return err
		}
		projects[i], logFiles[i] = project, directory+".log"
		log, err := os.Create(logFiles[i])
		if err != nil {
			return err
		}
		// Cancelling `go run` would end go alone and leave the check running, so the check is built and then run.
		program := directory + ".check"
		cloneCopy := filepath.Join(directory, project)
		build := exec.CommandContext(ctx, "go", "build", "-C", cloneCopy, "-o", program, "./check")
		check := exec.CommandContext(ctx, program, filepath.Join(projectSources, "confined"))
		check.Dir = cloneCopy
		build.Stdout, build.Stderr, check.Stdout, check.Stderr = log, log, log, log
		results[i] = make(chan error, 1)
		go func() {
			defer log.Close()
			err := execute.Run(build)
			if err == nil {
				err = execute.Run(check)
			}
			results[i] <- err
		}()
	}
	var failed []string
	for i, project := range projects {
		if <-results[i] != nil {
			failed = append(failed, project)
		}
		log, err := os.ReadFile(logFiles[i])
		if err != nil {
			return err
		}
		fmt.Printf("== %s\n%s", project, log)
	}
	if len(failed) > 0 {
		return errors.New("The checks of " + strings.Join(failed, " ") + " failed.")
	}
	return nil
}

func test(ctx context.Context, arguments []string) (failure error) {
	if len(arguments) < 3 {
		return errors.New("usage: test-projects <region> <log bucket> <directory>=<CodeCommit repository> ...")
	}
	region, logBucket := arguments[0], arguments[1]
	if err := os.Setenv("AWS_DEFAULT_REGION", region); err != nil {
		return err
	}
	if err := codecommit.Clone(region, arguments[2:]); err != nil {
		return err
	}
	fetchMetadata, ok := commands.InstanceMetadata()
	if !ok {
		return errors.New("IMDS must give a session token")
	}
	buildRun, ok := fetchMetadata("tags/instance/BuildRun")
	if !ok {
		return errors.New("IMDS must hold tags/instance/BuildRun")
	}
	// The repository's root is the clone whose commit the verdict names.
	if err := os.Chdir(".."); err != nil {
		return err
	}
	// The user data installed the release that go.dev named at that time, because the instance takes nothing from
	// the build instance. The hash names it, so a release between the two instances' reads fails the build.
	goRelease, err := os.ReadFile("go-version")
	if err != nil {
		return err
	}
	clones, err := filepath.Glob(projectSources + "/*")
	if err != nil {
		return err
	}
	var commits []string
	for _, clone := range append([]string{"."}, clones...) {
		commit, err := execute.Output(exec.Command("git", "-C", clone, "rev-parse", "HEAD"))
		if err != nil {
			return err
		}
		commits = append(commits, strings.TrimRight(commit, "\n"))
	}
	testedHash := sources.Hash(strings.TrimSpace(string(goRelease)), commits)
	// Every return from here on records a verdict, so a failed run also ends the build's wait.
	verdict := "failed"
	defer func() {
		record := exec.Command("aws", "s3api", "put-object", "--bucket", logBucket, "--key", "test-verdicts/"+buildRun+"/"+testedHash+"-"+verdict)
		record.Stdout, _ = os.OpenFile(os.DevNull, os.O_WRONLY, 0)
		failure = errors.Join(failure, execute.Run(record))
	}()
	if err := errors.Join(os.Setenv("PATH", "/go/bin:"+os.Getenv("PATH")), os.Setenv("GOTOOLCHAIN", "local")); err != nil {
		return err
	}
	if err := runChecks(ctx, clones); err != nil {
		return err
	}
	verdict = "passed"
	return nil
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	defer stop()
	if err := test(ctx, os.Args[1:]); err != nil {
		os.Stderr.WriteString("test-projects: " + err.Error() + "\n")
		os.Exit(1)
	}
}
