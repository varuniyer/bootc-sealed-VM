// Package buildstage starts the build-stage program on a build instance.
package buildstage

const program = "/usr/local/bin/build-stage"

// StagesDirectory holds the assembled stages, under the repository's root.
const StagesDirectory = "stages"

// CompileCommands returns the command lines that compile build-stage and the confined init that it runs each command under,
// from the repository's root, where confinedSources is confined's clone.
func CompileCommands(goCommand, confinedSources string) [][]string {
	return [][]string{
		{goCommand, "-C", "build-stage", "build", "-o", program, "."},
		{goCommand, "-C", confinedSources + "/init", "build", "-o", "/usr/local/bin/confined-init", "."},
	}
}

// CommandLine runs build-stage in a transient unit with a delegated cgroup of its own, in the repository's root.
// A stage's command shares the instance's network, so the unit denies IMDS, whose credentials sign releases.
func CommandLine(repository string, arguments ...string) []string {
	return append([]string{"systemd-run", "--quiet", "--wait", "--collect", "--pipe", "-p", "Delegate=yes",
		"-p", "IPAddressDeny=169.254.169.254 fd00:ec2::254", "-p", "WorkingDirectory=" + repository,
		program, "-work", StagesDirectory}, arguments...)
}
