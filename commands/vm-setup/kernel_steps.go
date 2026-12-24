package main

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"unsafe"
)

// selinuxfs is where the kernel's SELinux files are mounted.
const selinuxfs = "/sys/fs/selinux"

// loadPolicy mounts selinuxfs, sets enforcing mode as /etc/selinux/config states, and loads the policy of the
// newest version that the kernel reads.
func loadPolicy() bool {
	const configurationPath = "/etc/selinux/config"
	configuration, ok := readFile(configurationPath)
	if !ok {
		logLine(configurationPath + " could not be read.")
		return false
	}
	values := map[string]string{}
	for _, line := range strings.Split(configuration, "\n") {
		if name, value, set := strings.Cut(strings.TrimSpace(line), "="); set {
			values[name] = value
		}
	}
	if values["SELINUXTYPE"] == "" || values["SELINUX"] != "enforcing" && values["SELINUX"] != "permissive" {
		logLine(configurationPath + " must state SELINUXTYPE and an enforcing or permissive SELINUX.")
		return false
	}
	if err := syscall.Mount("selinuxfs", selinuxfs, "selinuxfs", syscall.MS_NOSUID|syscall.MS_NOEXEC, ""); err != nil && !errors.Is(err, syscall.EBUSY) {
		logLine("Mounting selinuxfs failed: " + err.Error())
		return false
	}
	// Enforcing mode starts ahead of the load, so a policy that fails to load leaves nothing permitted. A kernel
	// that enforces already stays so.
	if values["SELINUX"] == "enforcing" && !writeAtOnce(selinuxfs+"/enforce", "1") {
		return false
	}
	versionText, ok := readFile(selinuxfs + "/policyvers")
	newest, err := strconv.Atoi(strings.TrimSpace(versionText))
	if !ok || err != nil {
		logLine("The kernel states no policy version.")
		return false
	}
	directory := "/etc/selinux/" + values["SELINUXTYPE"] + "/policy"
	names, ok := listDirectory(directory)
	if !ok {
		logLine("The files of " + directory + " could not be listed.")
		return false
	}
	const policyPrefix = "policy."
	version, found := 0, false
	for _, name := range names {
		if number, err := strconv.Atoi(strings.TrimPrefix(name, policyPrefix)); err == nil && number <= newest {
			version, found = max(version, number), true
		}
	}
	if !found {
		logLine(directory + " holds no policy that the kernel reads.")
		return false
	}
	policy, ok := readFile(directory + "/" + policyPrefix + strconv.Itoa(version))
	if !ok {
		logLine("The policy of version " + strconv.Itoa(version) + " in " + directory + " could not be read.")
		return false
	}
	return writeAtOnce(selinuxfs+"/load", policy)
}

// relabelTrees gives each file under the roots the label that the policy's file_contexts state for its path, and
// keeps the label where they state none.
func relabelTrees(roots ...string) bool {
	// presentTexts returns the texts of the named files that the policy has.
	presentTexts := func(names ...string) []string {
		var read []string
		for _, name := range names {
			if text, ok := readFile(fileContextsDirectory + name); ok {
				read = append(read, text)
			}
		}
		return read
	}
	paths, ok := readFile(fileContextsDirectory + "file_contexts")
	if !ok {
		logLine("The policy's file_contexts could not be read.")
		return false
	}
	// libselinux reads the files beside file_contexts only where the policy has them.
	contexts, err := parseFileContexts(append([]string{paths}, presentTexts("file_contexts.homedirs", "file_contexts.local")...),
		presentTexts("file_contexts.subs", "file_contexts.subs_dist"))
	if err != nil {
		logLine(err.Error())
		return false
	}
	// A file of a customizable type keeps the label that a program chose for it.
	customizableTypesText, ok := readFile(contextsDirectory + "customizable_types")
	if !ok {
		logLine("The policy's customizable_types could not be read.")
		return false
	}
	customizableTypes := strings.Fields(customizableTypesText)
	attribute := []byte("security.selinux\x00")
	labeled := true
	for _, root := range roots {
		err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
			if errors.Is(err, fs.ErrNotExist) {
				return nil
			}
			if err != nil {
				return err
			}
			// The file's type, as file_contexts spells it.
			fileType := byte('-')
			for mode, letter := range map[fs.FileMode]byte{fs.ModeDir: 'd', fs.ModeSymlink: 'l', fs.ModeSocket: 's', fs.ModeNamedPipe: 'p',
				fs.ModeDevice: 'b', fs.ModeDevice | fs.ModeCharDevice: 'c'} {
				if entry.Type() == mode {
					fileType = letter
				}
			}
			name, err := syscall.BytePtrFromString(path)
			if err != nil {
				return err
			}
			label := make([]byte, 512)
			length, _, errno := syscall.Syscall6(syscall.SYS_LGETXATTR, uintptr(unsafe.Pointer(name)), uintptr(unsafe.Pointer(&attribute[0])),
				uintptr(unsafe.Pointer(&label[0])), uintptr(len(label)), 0, 0)
			current := ""
			switch errno {
			case 0:
				current = strings.TrimRight(string(label[:length]), "\x00")
			case syscall.ENODATA:
			case syscall.ENOTSUP, syscall.ENOENT:
				// A file system without labels, such as devpts, is passed over.
				return nil
			default:
				return &fs.PathError{Op: "lgetxattr", Path: path, Err: errno}
			}
			// A context's third field is its type.
			fields := strings.Split(current, ":")
			wanted, ok := contexts.lookup(path, fileType)
			if !ok || wanted == current || len(fields) > 2 && slices.Contains(customizableTypes, fields[2]) {
				return nil
			}
			value := append([]byte(wanted), 0)
			// The l calls label a symbolic link itself.
			_, _, errno = syscall.Syscall6(syscall.SYS_LSETXATTR, uintptr(unsafe.Pointer(name)), uintptr(unsafe.Pointer(&attribute[0])),
				uintptr(unsafe.Pointer(&value[0])), uintptr(len(value)), 0, 0)
			if errno != 0 && errno != syscall.ENOTSUP && errno != syscall.ENOENT {
				logLine("vm-setup could not label " + path + " as " + wanted + ".")
				labeled = false
			}
			return nil
		})
		if err != nil {
			logLine(err.Error())
			labeled = false
		}
	}
	return labeled
}

// setSysctls writes each name=value setting under /proc/sys.
func setSysctls(settings []string) bool {
	for _, setting := range settings {
		name, value, set := strings.Cut(setting, "=")
		if !set || !writeAtOnce("/proc/sys/"+strings.ReplaceAll(name, ".", "/"), value) {
			logLine("vm-setup could not set " + setting + ".")
			return false
		}
	}
	return true
}

// loadModules loads each module that the .conf files of directory list, after the modules it needs, and fails
// when they list none.
func loadModules(directory string) bool {
	entries, ok := listDirectory(directory)
	if !ok {
		logLine("The files of " + directory + " could not be listed.")
		return false
	}
	// A .conf file lists one module a line, apart from the lines that are blank or comments, which begin with "#" or ";".
	var modules []struct{ file, name string }
	for _, entry := range entries {
		if !strings.HasSuffix(entry, ".conf") {
			continue
		}
		file := directory + "/" + entry
		text, ok := readFile(file)
		if !ok {
			logLine("The module list " + file + " could not be read.")
			return false
		}
		for _, line := range strings.Split(text, "\n") {
			fields := strings.Fields(line)
			if len(fields) != 0 && fields[0][0] != '#' && fields[0][0] != ';' {
				modules = append(modules, struct{ file, name string }{file, fields[0]})
			}
		}
	}
	if len(modules) == 0 {
		logLine(directory + " names no module.")
		return false
	}
	release, ok := readFile("/proc/sys/kernel/osrelease")
	kernelDirectory := "/usr/lib/modules/" + strings.TrimSpace(release)
	dependencyList, dependenciesRead := readFile(kernelDirectory + "/modules.dep")
	builtinList, builtinRead := readFile(kernelDirectory + "/modules.builtin")
	if !ok || !dependenciesRead || !builtinRead {
		logLine("The lists of " + kernelDirectory + " could not be read.")
		return false
	}
	moduleFiles, dependencies, builtin := map[string]string{}, map[string][]string{}, map[string]bool{}
	for _, line := range strings.Split(dependencyList, "\n") {
		if file, rest, found := strings.Cut(line, ":"); found {
			moduleFiles[moduleName(file)] = file
			dependencies[file] = strings.Fields(rest)
		}
	}
	for _, line := range strings.Split(builtinList, "\n") {
		builtin[moduleName(line)] = true
	}
	var ordered []string
	var add func(file string)
	add = func(file string) {
		if slices.Contains(ordered, file) {
			return
		}
		for _, dependency := range dependencies[file] {
			add(dependency)
		}
		ordered = append(ordered, file)
	}
	for _, module := range modules {
		name := underscored(module.name)
		if file, found := moduleFiles[name]; found {
			add(file)
		} else if !builtin[name] {
			logLine(module.file + " names " + module.name + ", which the kernel lacks.")
			return false
		}
	}
	for _, file := range ordered {
		if !loadModule(kernelDirectory + "/" + file) {
			return false
		}
	}
	return true
}

// underscored returns the name with underscores in place of hyphens, which modprobe treats as one
// character in a module's name.
func underscored(name string) string {
	return strings.ReplaceAll(name, "-", "_")
}

// moduleName returns the name that modprobe gives the module file at path.
func moduleName(path string) string {
	name := path[strings.LastIndex(path, "/")+1:]
	if end := strings.Index(name, ".ko"); end >= 0 {
		name = name[:end]
	}
	return underscored(name)
}

// The variables and functions below are these steps' contact with the machine.

var readFile = func(path string) (string, bool) {
	data, err := os.ReadFile(path)
	return string(data), err == nil
}

var listDirectory = func(path string) ([]string, bool) {
	entries, err := os.ReadDir(path)
	names := make([]string, len(entries))
	for i, entry := range entries {
		names[i] = entry.Name()
	}
	return names, err == nil
}

var logLine = func(text string) { os.Stderr.WriteString(text + "\n") }

// writeAtOnce writes the content in one write, which the kernel's files take as one request.
func writeAtOnce(path string, content string) bool {
	file, err := os.OpenFile(path, os.O_WRONLY, 0)
	if err != nil {
		logLine(err.Error())
		return false
	}
	_, err = file.Write([]byte(content))
	if err := errors.Join(err, file.Close()); err != nil {
		logLine(err.Error())
		return false
	}
	return true
}

var loadModule = func(path string) bool {
	module, err := os.Open(path)
	if err != nil {
		logLine(err.Error())
		return false
	}
	defer module.Close()
	// The flag 4, MODULE_INIT_COMPRESSED_FILE, has the kernel decompress the module. 273 is finit_module
	// on arm64, the VM's one architecture.
	flags := uintptr(0)
	if !strings.HasSuffix(path, ".ko") {
		flags = 4
	}
	options := []byte{0}
	_, _, errno := syscall.Syscall(273, module.Fd(), uintptr(unsafe.Pointer(&options[0])), flags)
	if errno != 0 && errno != syscall.EEXIST {
		logLine("Loading " + path + " failed: " + errno.Error())
		return false
	}
	return true
}

func linkUp(name string) bool {
	socket, err := syscall.Socket(syscall.AF_INET, syscall.SOCK_DGRAM|syscall.SOCK_CLOEXEC, 0)
	if err != nil {
		logLine("socket: " + err.Error())
		return false
	}
	defer syscall.Close(socket)
	// struct ifreq holds the name in 16 bytes and then a union of 24, whose first two hold the flags.
	var request struct {
		name  [syscall.IFNAMSIZ]byte
		flags uint16
		_     [22]byte
	}
	copy(request.name[:syscall.IFNAMSIZ-1], name)
	for _, code := range []uintptr{syscall.SIOCGIFFLAGS, syscall.SIOCSIFFLAGS} {
		if _, _, errno := syscall.Syscall(syscall.SYS_IOCTL, uintptr(socket), code, uintptr(unsafe.Pointer(&request))); errno != 0 {
			logLine("Bringing " + name + " up failed: " + errno.Error())
			return false
		}
		request.flags |= syscall.IFF_UP
	}
	return true
}
