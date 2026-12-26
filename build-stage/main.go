// build-stage assembles root file systems from stages, and runs each stage's commands under confined.
package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"log"
	"maps"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"build-stage/registry"
)

// resultFile records an assembled stage's environment and working directory for the stages that start from it.
const resultFile = "result.json"

// rootRelative returns the form of an absolute path that os.Root takes.
func rootRelative(name string) string { return path.Clean("./" + strings.TrimPrefix(name, "/")) }

// A stage is one root file system: a signed base image, or an empty directory that its steps fill.
type stage struct {
	name          string
	argumentNames []string
	base          *baseImage
	steps         func(*stageRoot)
}

// A baseImage names a container image and the context file of the PEM public key that signs it.
type baseImage struct {
	image, keyFile string
}

// A result is what a later stage inherits from an assembled one.
type result struct {
	Environment      map[string]string
	WorkingDirectory string
}

// An assembler with a sourceBuilderTree takes that directory as the source-builder stage's tree.
type assembler struct {
	arguments               map[string]string
	context, work, confined string
	stepCgroup              string
	sourceBuilderTree       *string
}

func rootfsDirectory(directory string) string { return filepath.Join(directory, "rootfs") }

// assemble returns the directory of the stage, which it assembles when the work directory lacks it.
func (b assembler) assemble(stage *stage) (string, result, error) {
	assembled := result{Environment: map[string]string{"HOME": "/root"}, WorkingDirectory: "/"}
	// The replaced characters separate a path's parts and a reference's tag.
	key := stage.name
	given := b.givenArguments(stage)
	for _, argument := range slices.Sorted(maps.Keys(given)) {
		key += "-" + argument + "=" + strings.NewReplacer("/", "_", ":", "_").Replace(given[argument])
	}
	directory := filepath.Join(b.work, key)
	if stage.name == sourceBuilderName && b.sourceBuilderTree != nil {
		assembled.Environment["PATH"] = sourceBuilderPath
		if err := os.MkdirAll(directory, 0o700); err != nil {
			return "", assembled, err
		}
		if err := os.Symlink(*b.sourceBuilderTree, rootfsDirectory(directory)); err != nil && !errors.Is(err, fs.ErrExist) {
			return "", assembled, err
		}
		return directory, assembled, nil
	}
	record, err := os.ReadFile(filepath.Join(directory, resultFile))
	if err == nil {
		return directory, assembled, json.Unmarshal(record, &assembled)
	}
	if !errors.Is(err, fs.ErrNotExist) {
		return "", assembled, err
	}
	partial := directory + ".partial"
	if err := os.RemoveAll(partial); err != nil {
		return "", assembled, err
	}
	if err := os.Mkdir(partial, 0o700); err != nil {
		return "", assembled, err
	}
	if stage.base != nil {
		publicKey, err := os.ReadFile(filepath.Join(b.context, stage.base.keyFile))
		if err != nil {
			return "", assembled, err
		}
		environment, err := registry.Pull(stage.base.image, publicKey, rootfsDirectory(partial))
		if err != nil {
			return "", assembled, err
		}
		for _, assignment := range environment {
			variable, value, _ := strings.Cut(assignment, "=")
			assembled.Environment[variable] = value
		}
	} else {
		rootfsPath := rootfsDirectory(partial)
		if err := os.Mkdir(rootfsPath, 0o755); err != nil {
			return "", assembled, err
		}
		r := &stageRoot{assembler: b, stage: stage, rootfsPath: rootfsPath, assembled: &assembled}
		if stage.steps(r); r.failure != nil {
			return "", assembled, fmt.Errorf("The stage %s failed: %w", stage.name, r.failure)
		}
	}
	record, err = json.Marshal(assembled)
	if err != nil {
		return "", assembled, err
	}
	if err := os.WriteFile(filepath.Join(partial, resultFile), record, 0o600); err != nil {
		return "", assembled, err
	}
	return directory, assembled, os.Rename(partial, directory)
}

func (b assembler) givenArguments(stage *stage) map[string]string {
	given := map[string]string{}
	for _, argument := range stage.argumentNames {
		if value, ok := b.arguments[argument]; ok {
			given[argument] = value
		}
	}
	return given
}

// A stageRoot is a stage's root file system while its steps run. The first failure stops the later steps.
// The user, the binds, and the loopback-only network hold for the steps after the one that sets them.
// A disconnected stage's commands have a loopback interface alone.
type stageRoot struct {
	assembler
	stage        *stage
	rootfsPath   string
	assembled    *result
	owner        *ownerIDs
	user         *int
	binds        []bind
	disconnected bool
	failure      error
}

func (r *stageRoot) step(perform func() error) {
	if r.failure == nil {
		r.failure = perform()
	}
}

// from starts the stage with the parent's files, environment, and working directory.
func (r *stageRoot) from(dependency *stage) {
	r.step(func() error {
		directory, inherited, err := r.assemble(dependency)
		if err != nil {
			return err
		}
		maps.Copy(r.assembled.Environment, inherited.Environment)
		r.assembled.WorkingDirectory = inherited.WorkingDirectory
		return r.copyTree(rootfsDirectory(directory), []string{"."}, "/", nil)
	})
}

func (r *stageRoot) copy(target string, sources ...string) {
	r.step(func() error {
		owner := r.owner
		if owner == nil {
			owner = &ownerIDs{}
		}
		return r.copyTree(r.context, sources, target, owner)
	})
}

func (r *stageRoot) copyFrom(dependency *stage, target string, sources ...string) {
	r.step(func() error {
		directory, _, err := r.assemble(dependency)
		if err != nil {
			return err
		}
		return r.copyTree(rootfsDirectory(directory), sources, target, r.owner)
	})
}

func (r *stageRoot) copyTree(sourceDirectory string, sources []string, target string, owner *ownerIDs) error {
	source, err := os.OpenRoot(sourceDirectory)
	if err != nil {
		return err
	}
	defer source.Close()
	root, err := os.OpenRoot(r.rootfsPath)
	if err != nil {
		return err
	}
	defer root.Close()
	for _, name := range sources {
		from := rootRelative(name)
		to := rootRelative(target)
		info, err := source.Lstat(from)
		if err != nil {
			return err
		}
		// A file goes into a target that names a directory.
		if existing, err := root.Stat(to); !info.IsDir() && (strings.HasSuffix(target, "/") || (err == nil && existing.IsDir())) {
			to = path.Join(to, path.Base(from))
		}
		if err := root.MkdirAll(path.Dir(to), 0o755); err != nil {
			return err
		}
		if err := (copier{source, root, owner, map[uint64]string{}}).copy(from, to); err != nil {
			return err
		}
	}
	return nil
}

// giveTo makes the user of this number and group 0 own what later copies place. Without it, root owns what
// copy places, and copyFrom keeps each source's owner.
func (r *stageRoot) giveTo(user int) { r.owner = &ownerIDs{user, 0} }

// setEnvironment takes assignments as NAME=value, which later stages inherit.
func (r *stageRoot) setEnvironment(assignments ...string) {
	for _, assignment := range assignments {
		name, value, _ := strings.Cut(assignment, "=")
		r.assembled.Environment[name] = value
	}
}

func (r *stageRoot) changeDirectory(name string) {
	r.step(func() error {
		r.assembled.WorkingDirectory = name
		root, err := os.OpenRoot(r.rootfsPath)
		if err != nil {
			return err
		}
		defer root.Close()
		return root.MkdirAll(rootRelative(name), 0o755)
	})
}

// A bind is one of a confined configuration's mounts.
type bind struct {
	Source   string `json:"source"`
	Target   string `json:"target"`
	Writable bool   `json:"writable,omitempty"`
}

func (r *stageRoot) run(command ...string) {
	r.step(func() (failure error) {
		text := strings.Join(command, " ")
		defer func() {
			if failure != nil {
				failure = fmt.Errorf("The command %s failed: %w", text, failure)
			}
		}()
		environment := maps.Clone(r.assembled.Environment)
		maps.Copy(environment, r.givenArguments(r.stage))
		root, err := os.OpenRoot(r.rootfsPath)
		if err != nil {
			return err
		}
		defer root.Close()
		// confined looks a name up in two directories alone, so the program is found on the stage's PATH here.
		command = slices.Clone(command)
		if !strings.Contains(command[0], "/") {
			for _, directory := range filepath.SplitList(environment["PATH"]) {
				candidate := path.Join(directory, command[0])
				if _, err := root.Lstat(rootRelative(candidate)); err == nil {
					command[0] = candidate
					break
				}
			}
		}
		var binds []bind
		service := map[string]any{"name": "step", "command": command, "wait": true, "unlimited_log": true}
		if r.disconnected {
			service["private_network_namespace"] = struct{}{}
		} else {
			binds = append(binds, bind{Source: "/etc/resolv.conf", Target: "/etc/resolv.conf"})
		}
		binds = append(binds, r.binds...)
		service["environment"] = func() (variables []string) {
			for _, name := range slices.Sorted(maps.Keys(environment)) {
				variables = append(variables, name+"="+environment[name])
			}
			return variables
		}()
		if r.user == nil {
			service["capabilities"] = []string{"CAP_CHOWN", "CAP_DAC_OVERRIDE", "CAP_FOWNER", "CAP_FSETID", "CAP_KILL", "CAP_NET_BIND_SERVICE",
				"CAP_SETFCAP", "CAP_SETGID", "CAP_SETPCAP", "CAP_SETUID", "CAP_SYS_CHROOT"}
		} else {
			service["user_number"], service["group_number"] = *r.user, *r.user
		}
		service["image_root"] = map[string]any{"directory": r.rootfsPath, "working_directory": r.assembled.WorkingDirectory, "binds": binds}
		configuration, err := json.Marshal(map[string]any{"services": []any{service}})
		if err != nil {
			return err
		}
		configurationFile := filepath.Join(r.work, "step.json")
		if err := os.WriteFile(configurationFile, configuration, 0o600); err != nil {
			return err
		}
		// The stage keeps only its own files, so the mount points that confined adds are removed.
		added := []string{"proc", "sys", "dev"}
		for _, bound := range binds {
			added = append(added, rootRelative(bound.Target))
		}
		added = slices.DeleteFunc(added, func(name string) bool {
			_, err := root.Lstat(name)
			return err == nil
		})
		if err := os.Mkdir(r.stepCgroup, 0o755); err != nil {
			return err
		}
		cgroup, err := os.Open(r.stepCgroup)
		if err != nil {
			return err
		}
		defer cgroup.Close()
		started := time.Now()
		log.Printf("The stage %s runs %s.", r.stage.name, text)
		run := exec.Command(r.confined, "run", configurationFile, r.stepCgroup)
		run.Stdout, run.Stderr = os.Stdout, os.Stderr
		run.SysProcAttr = &syscall.SysProcAttr{UseCgroupFD: true, CgroupFD: int(cgroup.Fd())}
		exited := run.Run()
		log.Printf("The command ran for %s.", time.Since(started).Round(time.Second))
		// confined leaves empty cgroups below the step's, and the kernel removes a cgroup from its leaves up.
		entries, err := os.ReadDir(r.stepCgroup)
		for _, entry := range entries {
			if entry.IsDir() {
				err = errors.Join(err, os.Remove(filepath.Join(r.stepCgroup, entry.Name())))
			}
		}
		err = errors.Join(exited, err, os.Remove(r.stepCgroup))
		for _, name := range added {
			if removal := root.Remove(name); removal != nil && !errors.Is(removal, fs.ErrNotExist) {
				err = errors.Join(err, removal)
			}
		}
		return err
	})
}

func main() {
	log.SetFlags(0)
	context := flag.String("context", ".", "Name the directory that context copies read.")
	work := flag.String("work", "", "Name the directory that holds the assembled stages.")
	confined := flag.String("confined", "/usr/local/bin/confined-init", "Name the confined init program.")
	var inStage, workingDirectory *string
	flag.Func("in", "Name the stage in whose root the command after -- runs, with only a loopback interface.", func(text string) error {
		inStage = &text
		return nil
	})
	flag.Func("working-directory", "Name the directory of the stage's root where -in's command starts.", func(text string) error {
		workingDirectory = &text
		return nil
	})
	var binds []bind
	for name, writable := range map[string]bool{"bind": false, "bind-writable": true} {
		flag.Func(name, "Mount SOURCE:TARGET into -in's root.", func(text string) error {
			source, target, ok := strings.Cut(text, ":")
			if !ok {
				return errors.New("A bind takes the form SOURCE:TARGET.")
			}
			absolute, err := filepath.Abs(source)
			binds = append(binds, bind{Source: absolute, Target: target, Writable: writable})
			return err
		})
	}
	var sourceBuilderTree *string
	flag.Func("source-builder", "Use this directory as the source-builder stage's tree.", func(text string) error {
		absolute, err := filepath.Abs(text)
		sourceBuilderTree = &absolute
		return err
	})
	copies := map[string]string{}
	flag.Func("output", "Copy SOURCE:DESTINATION out of the last stage.", func(text string) error {
		source, destination, ok := strings.Cut(text, ":")
		if !ok {
			return errors.New("An output takes the form SOURCE:DESTINATION.")
		}
		copies[source] = destination
		return nil
	})
	flag.Parse()
	operands, command := flag.Args(), []string(nil)
	if separator := slices.Index(operands, "--"); separator >= 0 {
		operands, command = operands[:separator], operands[separator+1:]
	}
	arguments := map[string]string{}
	var targets []*stage
	findStage := func(name string) *stage {
		index := slices.IndexFunc(stages, func(s *stage) bool { return s.name == name })
		if index < 0 {
			log.Fatalf("The program has no stage named %s.", name)
		}
		return stages[index]
	}
	for _, operand := range operands {
		if name, value, ok := strings.Cut(operand, "="); ok {
			arguments[name] = value
		} else {
			targets = append(targets, findStage(operand))
		}
	}
	if *work == "" || (inStage == nil) != (command == nil) || (inStage == nil) == (len(targets) == 0) {
		log.Fatal("Run the program as: build-stage -work DIRECTORY [flags] STAGE... [NAME=value...], or with -in STAGE [NAME=value...] -- COMMAND...")
	}
	// A cgroup with children holds processes only in those children, so the program moves into one beside the steps'.
	membership, err := os.ReadFile("/proc/self/cgroup")
	if err != nil {
		log.Fatal(err)
	}
	delegated := "/sys/fs/cgroup" + strings.TrimSpace(strings.TrimPrefix(string(membership), "0::"))
	if err := os.Mkdir(delegated+"/build-stage", 0o755); err != nil {
		log.Fatal(err)
	}
	if err := os.WriteFile(delegated+"/build-stage/cgroup.procs", []byte(strconv.Itoa(os.Getpid())), 0o644); err != nil {
		log.Fatal(err)
	}
	if err := os.WriteFile(delegated+"/cgroup.subtree_control", []byte("+memory +pids +cpu"), 0o644); err != nil {
		log.Fatal(err)
	}
	workDirectory, err := filepath.Abs(*work)
	if err != nil {
		log.Fatal(err)
	}
	if err := os.MkdirAll(workDirectory, 0o700); err != nil {
		log.Fatal(err)
	}
	b := assembler{arguments: arguments, context: *context, work: workDirectory, confined: *confined, stepCgroup: delegated + "/step", sourceBuilderTree: sourceBuilderTree}
	if inStage != nil {
		entered := findStage(*inStage)
		stageDirectory, assembled, err := b.assemble(entered)
		if err != nil {
			log.Fatal(err)
		}
		if workingDirectory != nil {
			assembled.WorkingDirectory = *workingDirectory
		}
		r := &stageRoot{assembler: b, stage: entered, rootfsPath: rootfsDirectory(stageDirectory), assembled: &assembled,
			binds: binds, disconnected: true}
		if r.run(command...); r.failure != nil {
			log.Fatal(r.failure)
		}
		return
	}
	var last string
	for _, target := range targets {
		if last, _, err = b.assemble(target); err != nil {
			log.Fatal(err)
		}
	}
	for source, destination := range copies {
		if err := os.MkdirAll(destination, 0o755); err != nil {
			log.Fatal(err)
		}
		r := &stageRoot{assembler: b, rootfsPath: destination}
		if err := r.copyTree(rootfsDirectory(last), []string{source}, "/", nil); err != nil {
			log.Fatal(err)
		}
	}
}
