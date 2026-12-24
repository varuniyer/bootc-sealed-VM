package main

import (
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"commands/execute"
)

// target is the triplet of the cross compiler. It differs from the bootstrap's triplet, so each configure script
// takes the toolchain's own compiler and libraries.
const target = "aarch64-bootstrap-linux-gnu"

// crossDirectory is the cross compiler's directory within sysroot.
const crossDirectory = "/cross"

// builder builds the toolchain's packages from the unpacked sources into sysroot. build is the triplet of the running
// system's compiler, and tools is a path list, ending in a colon, of the programs built for the bootstrap.
type builder struct {
	sourcesDirectory, sysroot, work string
	tools                           string
	build                           string
	jobs                            string
}

func (b *builder) crossPrefix() string { return b.sysroot + crossDirectory }

func (b *builder) run(directory string, commandLine ...string) error {
	command := exec.Command(commandLine[0], commandLine[1:]...)
	command.Dir = directory
	// gnulib and Perl refuse to configure as root without the setting, and the build runs as root in its container.
	command.Env = append(os.Environ(), "LC_ALL=POSIX", "PATH="+b.tools+b.crossPrefix()+"/bin:"+os.Getenv("PATH"),
		"CONFIG_SITE="+b.sysroot+"/usr/share/config.site", "MAKEINFO=true", "CFLAGS=-O2", "CXXFLAGS=-O2", "FORCE_UNSAFE_CONFIGURE=1")
	return execute.Run(command)
}

func (b *builder) make(directory string, arguments ...string) error {
	return b.run(directory, b.makeCommand(arguments...)...)
}

func (b *builder) install(directory string, targets ...string) error {
	return b.run(directory, append([]string{"make", "DESTDIR=" + b.sysroot}, targets...)...)
}

func concatenate(destination string, files ...string) error {
	var content []byte
	for _, file := range files {
		part, err := os.ReadFile(file)
		if err != nil {
			return err
		}
		content = append(content, part...)
	}
	return os.WriteFile(destination, content, 0o644)
}

// removeLibtoolArchives removes the .la files under directory, which would name the sysroot's directories.
func removeLibtoolArchives(directory string) error {
	return filepath.WalkDir(directory, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() || !strings.HasSuffix(path, ".la") {
			return err
		}
		return os.Remove(path)
	})
}

// readCounted returns the file's content, and fails unless it holds the text count times.
func readCounted(file, text string, count int) (string, error) {
	content, err := os.ReadFile(file)
	if err != nil {
		return "", err
	}
	if found := strings.Count(string(content), text); found != count {
		return "", errors.New(file + " holds " + strconv.Itoa(found) + " times " + text + ", not " + strconv.Itoa(count))
	}
	return string(content), nil
}

// replace substitutes text in the file, and fails unless the file holds it count times.
func replace(file, old, replacement string, count int) error {
	content, err := readCounted(file, old, count)
	if err != nil {
		return err
	}
	return os.WriteFile(file, []byte(strings.ReplaceAll(content, old, replacement)), 0o644)
}

// copyTree returns the path of a copy of the source's tree under the work directory, which a step may change.
func (b *builder) copyTree(source, stepName string) (string, error) {
	tree := filepath.Join(b.work, stepName)
	if err := os.RemoveAll(tree); err != nil {
		return "", err
	}
	return tree, b.run(b.work, "cp", "-a", filepath.Join(b.sourcesDirectory, source), tree)
}

// makeBuildDirectory makes the directory that a package is configured in apart from its sources.
func makeBuildDirectory(tree string) (string, error) {
	directory := filepath.Join(tree, "build")
	return directory, os.Mkdir(directory, 0o755)
}

// linuxHeaders installs the kernel's headers, which glibc builds against.
func (b *builder) linuxHeaders(tree string) error {
	if err := b.make(tree, "headers"); err != nil {
		return err
	}
	headers := filepath.Join(tree, "usr/include")
	return filepath.WalkDir(headers, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() || !strings.HasSuffix(path, ".h") {
			return err
		}
		relative, err := filepath.Rel(headers, path)
		if err != nil {
			return err
		}
		destination := filepath.Join(b.sysroot, "usr/include", relative)
		if err := os.MkdirAll(filepath.Dir(destination), 0o755); err != nil {
			return err
		}
		return concatenate(destination, path)
	})
}

// gccVersion returns the version that names the directories of gcc's files.
func gccVersion(tree string) (string, error) {
	version, err := os.ReadFile(filepath.Join(tree, "gcc/BASE-VER"))
	return strings.TrimSpace(string(version)), err
}

func (b *builder) configureAndMake(directory string, configure ...string) error {
	if err := b.run(directory, configure...); err != nil {
		return err
	}
	return b.make(directory)
}

// gccSources links the arithmetic libraries into gcc's tree, which its build compiles with it, and places its
// 64-bit libraries in lib.
func (b *builder) gccSources(tree string) error {
	for _, library := range []string{"gmp", "mpfr", "mpc"} {
		if err := os.Symlink(filepath.Join(b.sourcesDirectory, library), filepath.Join(tree, library)); err != nil {
			return err
		}
	}
	return replace(filepath.Join(tree, "gcc/config/aarch64/t-aarch64-linux"), "mabi.lp64=../lib64", "mabi.lp64=../lib", 1)
}

var binutilsOptions = []string{"--disable-nls", "--enable-gprofng=no", "--disable-werror", "--enable-new-dtags", "--enable-default-hash-style=gnu"}

var gccOptions = []string{"--enable-default-pie", "--enable-default-ssp", "--disable-nls", "--disable-multilib", "--disable-libatomic",
	"--disable-libgomp", "--disable-libquadmath", "--disable-libssp", "--disable-libvtv", "--enable-languages=c,c++"}

func (b *builder) crossBinutils(tree string) error {
	directory, err := makeBuildDirectory(tree)
	if err != nil {
		return err
	}
	if err := b.configureAndMake(directory, append([]string{"../configure", "--prefix=" + b.crossPrefix(), "--with-sysroot=" + b.sysroot,
		"--target=" + target}, binutilsOptions...)...); err != nil {
		return err
	}
	return b.run(directory, "make", "install")
}

func (b *builder) crossGCC(tree string) error {
	if err := b.gccSources(tree); err != nil {
		return err
	}
	version, err := gccVersion(tree)
	if err != nil {
		return err
	}
	directory, err := makeBuildDirectory(tree)
	if err != nil {
		return err
	}
	if err := b.configureAndMake(directory, append([]string{"../configure", "--target=" + target, "--prefix=" + b.crossPrefix(), "--with-sysroot=" + b.sysroot,
		"--with-newlib", "--without-headers", "--disable-shared", "--disable-threads", "--disable-libstdcxx"}, gccOptions...)...); err != nil {
		return err
	}
	if err := b.run(directory, "make", "install"); err != nil {
		return err
	}
	// gcc built without headers installs a limits.h that lacks the C library's.
	return concatenate(b.crossPrefix()+"/lib/gcc/"+target+"/"+version+"/include/limits.h", tree+"/gcc/limitx.h", tree+"/gcc/glimits.h", tree+"/gcc/limity.h")
}

func (b *builder) glibc(tree string) error {
	directory, err := makeBuildDirectory(tree)
	if err != nil {
		return err
	}
	// rtlddir puts the dynamic linker in usr/lib, where /lib points.
	if err := os.WriteFile(filepath.Join(directory, "configparms"), []byte("rootsbindir=/usr/sbin\nrtlddir=/usr/lib\n"), 0o644); err != nil {
		return err
	}
	if err := b.configureAndMake(directory, "../configure", "--prefix=/usr", "--host="+target, "--build="+b.build, "--disable-nscd",
		"libc_cv_slibdir=/usr/lib", "--enable-kernel=6.12"); err != nil {
		return err
	}
	return b.install(directory, "install")
}

func (b *builder) libstdcxx(tree string) error {
	version, err := gccVersion(tree)
	if err != nil {
		return err
	}
	directory, err := makeBuildDirectory(tree)
	if err != nil {
		return err
	}
	if err := b.configureAndMake(directory, "../libstdc++-v3/configure", "--host="+target, "--build="+b.build, "--prefix=/usr", "--disable-multilib",
		"--disable-nls", "--disable-libstdcxx-pch", "--with-gxx-include-dir="+crossDirectory+"/"+target+"/include/c++/"+version); err != nil {
		return err
	}
	return b.install(directory, "install")
}

func (b *builder) autotools(arguments ...string) func(string) error {
	return func(tree string) error {
		if err := b.configureAndMake(tree, append([]string{"./configure", "--prefix=/usr", "--host=" + target, "--build=" + b.build}, arguments...)...); err != nil {
			return err
		}
		return b.install(tree, "install")
	}
}

func (b *builder) bash(tree string) error {
	// configure cannot run a test while cross compiling and would take the C library's getcwd for broken.
	if err := b.autotools("--without-bash-malloc", "bash_cv_getcwd_malloc=yes")(tree); err != nil {
		return err
	}
	return os.Symlink("bash", b.sysroot+"/usr/bin/sh")
}

func (b *builder) gawk(tree string) error {
	// Its extras install nothing that a build runs.
	if err := replace(filepath.Join(tree, "Makefile.in"), "extras", "", 2); err != nil {
		return err
	}
	return b.autotools()(tree)
}

func (b *builder) gzip(tree string) error {
	// gzip.h makes `head` a macro, which would rewrite a member of arm64's signal context, so signal.h comes first.
	if err := replace(filepath.Join(tree, "gzip.c"), `#include "gzip.h"`, "#include <signal.h>\n#include \"gzip.h\"", 1); err != nil {
		return err
	}
	return b.autotools()(tree)
}

func (b *builder) e2fsprogs(tree string) error {
	if err := b.autotools("--sysconfdir=/etc", "--disable-nls", "--disable-fsck", "--disable-uuidd")(tree); err != nil {
		return err
	}
	return b.install(tree, "install-libs")
}

func (b *builder) binutils(tree string) error {
	// The release's libtool would otherwise record the sysroot's directories in a relinked library.
	// The second of the two assignments is the one of an installed library's relink.
	libtool := filepath.Join(tree, "ltmain.sh")
	const added = `add_dir="$add_dir -L$inst_prefix_dir$libdir"`
	content, err := readCounted(libtool, added, 2)
	if err != nil {
		return err
	}
	at := strings.LastIndex(content, added)
	if err := os.WriteFile(libtool, []byte(content[:at]+`add_dir="-L$inst_prefix_dir$libdir"`+content[at+len(added):]), 0o644); err != nil {
		return err
	}
	directory, err := makeBuildDirectory(tree)
	if err != nil {
		return err
	}
	if err := b.configureAndMake(directory, append([]string{"../configure", "--prefix=/usr", "--build=" + b.build, "--host=" + target,
		"--enable-shared", "--enable-64-bit-bfd"}, binutilsOptions...)...); err != nil {
		return err
	}
	return b.install(directory, "install")
}

func (b *builder) gcc(tree string) error {
	if err := b.gccSources(tree); err != nil {
		return err
	}
	// The cross compiler was built without threads, and these libraries take the C library's.
	for _, file := range []string{"libgcc/Makefile.in", "libstdc++-v3/include/Makefile.in"} {
		content, err := os.ReadFile(filepath.Join(tree, file))
		if err != nil {
			return err
		}
		threadHeader := regexp.MustCompile(`(thread_header =.*?)@[^@\n]*@`)
		if !threadHeader.Match(content) {
			return errors.New(file + " sets no thread_header")
		}
		if err := os.WriteFile(filepath.Join(tree, file), threadHeader.ReplaceAll(content, []byte("${1}gthr-posix.h")), 0o644); err != nil {
			return err
		}
	}
	directory, err := makeBuildDirectory(tree)
	if err != nil {
		return err
	}
	if err := b.configureAndMake(directory, append([]string{"../configure", "--build=" + b.build, "--host=" + target, "--target=" + target,
		"LDFLAGS_FOR_TARGET=-L" + directory + "/" + target + "/libgcc", "--prefix=/usr", "--with-build-sysroot=" + b.sysroot,
		"--disable-libsanitizer"}, gccOptions...)...); err != nil {
		return err
	}
	if err := b.install(directory, "install"); err != nil {
		return err
	}
	return os.Symlink("gcc", b.sysroot+"/usr/bin/cc")
}

type step struct {
	name, source string
	buildPackage func(tree string) error
}

// crossSteps are the toolchain's packages in build order.
func (b *builder) crossSteps() []step {
	return []step{
		{"linux-headers", "linux", b.linuxHeaders},
		{"cross-binutils", "binutils", b.crossBinutils},
		{"cross-gcc", "gcc", b.crossGCC},
		{"glibc", "glibc", b.glibc},
		{"libstdcxx", "gcc", b.libstdcxx},
		{"m4", "m4", b.autotools()},
		{"bash", "bash", b.bash},
		{"coreutils", "coreutils", b.autotools("--enable-no-install-program=kill,uptime")},
		{"diffutils", "diffutils", b.autotools("gl_cv_func_strcasecmp_works=y")},
		{"findutils", "findutils", b.autotools("--localstatedir=/var/lib/locate")},
		{"gawk", "gawk", b.gawk},
		{"grep", "grep", b.autotools()},
		{"gzip", "gzip", b.gzip},
		{"make", "make", b.autotools()},
		{"sed", "sed", b.autotools()},
		{"tar", "tar", b.autotools()},
		{"xz", "xz", b.withoutStatic()},
		{"e2fsprogs", "e2fsprogs", b.e2fsprogs},
		{"binutils", "binutils", b.binutils},
		{"gcc", "gcc", b.gcc},
	}
}

// cross builds the sysroot, and then drops the cross compiler and the libtool archives from it.
func (b *builder) cross() error {
	// /bin, /sbin, /lib, and /lib64 are links into usr.
	for _, directory := range []string{"etc", "tmp", "var", "usr/bin", "usr/include", "usr/lib", "usr/sbin"} {
		if err := os.MkdirAll(filepath.Join(b.sysroot, directory), 0o755); err != nil {
			return err
		}
	}
	for link, destination := range map[string]string{"bin": "usr/bin", "sbin": "usr/sbin", "lib": "usr/lib", "lib64": "usr/lib"} {
		if err := os.Symlink(destination, filepath.Join(b.sysroot, link)); err != nil && !errors.Is(err, os.ErrExist) {
			return err
		}
	}
	if err := os.Chmod(filepath.Join(b.sysroot, "tmp"), 0o777|os.ModeSticky); err != nil {
		return err
	}
	// A build names root and the unprivileged user of the kernel's compile.
	for file, content := range map[string]string{
		"etc/passwd": "root:x:0:0:root:/root:/bin/sh\nnobody:x:65534:65534:nobody:/nonexistent:/usr/sbin/nologin\n",
		"etc/group":  "root:x:0:\nnobody:x:65534:\n",
	} {
		if err := os.WriteFile(filepath.Join(b.sysroot, file), []byte(content), 0o644); err != nil {
			return err
		}
	}
	// The bootstrap builds its own bison, which glibc's build takes and Red Hat's UBI lacks.
	toolsDirectory := filepath.Join(b.work, "tools")
	if _, err := os.Stat(toolsDirectory + "/bin/bison"); err != nil {
		tree, err := b.copyTree("bison", "bootstrap-bison")
		if err != nil {
			return err
		}
		for _, commandLine := range [][]string{{"./configure", "--prefix=" + toolsDirectory}, b.makeCommand(), {"make", "install"}} {
			if err := b.run(tree, commandLine...); err != nil {
				return err
			}
		}
		if err := os.RemoveAll(tree); err != nil {
			return err
		}
	}
	b.tools = toolsDirectory + "/bin:"
	if err := b.runSteps(b.crossSteps()); err != nil {
		return err
	}
	if err := os.RemoveAll(b.crossPrefix()); err != nil {
		return err
	}
	return removeLibtoolArchives(b.sysroot + "/usr/lib")
}

// runSteps runs the steps in order. A step's stamp in the work directory records that it has run, so a later run skips it.
func (b *builder) runSteps(steps []step) error {
	for _, current := range steps {
		stamp := filepath.Join(b.work, current.name+".done")
		if _, err := os.Stat(stamp); err == nil {
			continue
		}
		tree, err := b.copyTree(current.source, current.name)
		if err != nil {
			return err
		}
		if err := current.buildPackage(tree); err != nil {
			return err
		}
		if err := errors.Join(os.RemoveAll(tree), os.WriteFile(stamp, nil, 0o644)); err != nil {
			return err
		}
	}
	return nil
}
