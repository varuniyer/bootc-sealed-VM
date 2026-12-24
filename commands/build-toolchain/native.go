package main

import "os"

// runEach stops at the first command line that fails.
func (b *builder) runEach(commandLines ...[]string) func(string) error {
	return func(tree string) error {
		for _, commandLine := range commandLines {
			if err := b.run(tree, commandLine...); err != nil {
				return err
			}
		}
		return nil
	}
}

func (b *builder) makeCommand(arguments ...string) []string {
	return append([]string{"make", "-j" + b.jobs}, arguments...)
}

// withoutStatic is autotools without the static libraries, which nothing links.
func (b *builder) withoutStatic(arguments ...string) func(string) error {
	return b.autotools(append([]string{"--disable-static"}, arguments...)...)
}

// elfutils builds libelf alone, which the kernel's host programs link.
func (b *builder) elfutils(tree string) error {
	if err := b.runEach(
		[]string{"./configure", "--prefix=/usr", "--disable-debuginfod", "--enable-libdebuginfod=dummy", "--disable-nls", "CFLAGS=-O2 -Wno-error"},
		b.makeCommand("-C", "lib"), b.makeCommand("-C", "libelf"), []string{"make", "-C", "libelf", "install"},
	)(tree); err != nil {
		return err
	}
	return b.run(tree, "install", "-m644", "config/libelf.pc", "/usr/lib/pkgconfig/libelf.pc")
}

// utilLinux builds sfdisk and the libraries, and getopt, which SELinux's reference policy runs and
// --disable-all-programs leaves out without an option to add it back.
func (b *builder) utilLinux(tree string) error {
	// Under "check" configure leaves cfdisk out, which needs ncurses.
	if err := b.withoutStatic("--disable-all-programs", "--enable-fdisks=check", "--enable-libfdisk", "--enable-libsmartcols", "--enable-libuuid",
		"--enable-libblkid", "--without-ncurses", "--without-ncursesw", "--without-readline", "--without-systemd",
		"--disable-bash-completion", "--without-python")(tree); err != nil {
		return err
	}
	return b.run(tree, "gcc", "-O2", "-include", "config.h", "-Iinclude", "-ffunction-sections", "-Wl,--gc-sections",
		"misc-utils/getopt.c", "lib/strutils.c", "-o", "/usr/bin/getopt")
}

// gitOptions leave out git's translations, scripting languages, and graphical programs, and its XML parser for
// pushes over WebDAV.
var gitOptions = []string{"prefix=/usr", "NO_GETTEXT=1", "NO_TCLTK=1", "NO_PERL=1", "NO_PYTHON=1", "NO_RUST=1", "NO_EXPAT=1", "NO_OPENSSL=1", "INSTALL_SYMLINKS=1"}

// nativeSteps are the packages that the sysroot's own compiler builds, each after the ones that it links or runs.
func (b *builder) nativeSteps() []step {
	configure := []string{"./configure", "--prefix=/usr"}
	install := []string{"make", "install"}
	selinuxLibrary := b.runEach(b.makeCommand("PREFIX=/usr", "SHLIBDIR=/usr/lib"), []string{"make", "PREFIX=/usr", "SHLIBDIR=/usr/lib", "install"})
	const zstdPrefix = "prefix=/usr"
	return []step{
		{"zlib", "zlib", b.runEach(configure, b.makeCommand(), install)},
		// bzip2's Makefile sets its own flags, and libraries that link the static one need position independent code.
		{"bzip2", "bzip2", b.runEach([]string{"make", "install", "PREFIX=/usr", "CFLAGS=-O2 -fPIC -D_FILE_OFFSET_BITS=64"})},
		{"zstd", "zstd", b.runEach(b.makeCommand("-C", "lib", zstdPrefix), []string{"make", "-C", "lib", "install", zstdPrefix},
			b.makeCommand("-C", "programs", zstdPrefix), []string{"make", "-C", "programs", "install", zstdPrefix})},
		// A kernel's gcc plugins include gcc's headers, which include these libraries' headers. gcc's own build compiles
		// its copies in its tree and installs none.
		{"gmp", "gmp", b.withoutStatic("CFLAGS=-O2 -std=gnu17")},
		{"mpfr", "mpfr", b.withoutStatic()},
		{"mpc", "mpc", b.withoutStatic()},
		{"perl", "perl", b.runEach([]string{"sh", "Configure", "-des", "-Dprefix=/usr", "-Dcc=gcc", "-Dman1dir=none", "-Dman3dir=none"}, b.makeCommand(), install)},
		{"openssl", "openssl", b.runEach([]string{"./Configure", "--prefix=/usr", "--openssldir=/etc/ssl", "--libdir=lib", "shared", "no-docs", "no-tests"},
			b.makeCommand(), []string{"make", "install_sw", "install_ssldirs"})},
		{"bison", "bison", b.autotools()},
		{"flex", "flex", b.autotools()},
		// bc's Makefile runs makeinfo whatever the environment's MAKEINFO holds.
		{"bc", "bc", b.runEach(configure, b.makeCommand("MAKEINFO=true"), append(install, "MAKEINFO=true"))},
		// Python 3.13's ssl module fails to load with OpenSSL 4, and its install then fails.
		{"python", "python", b.runEach(append(configure, "--without-ensurepip", "py_cv_module__ssl=n/a"), b.makeCommand(), install)},
		{"pkg-config", "pkg-config", b.autotools("--with-internal-glib", "CFLAGS=-O2 -std=gnu17 -Wno-int-conversion")},
		{"elfutils", "elfutils", b.elfutils},
		{"kmod", "kmod", b.autotools("--sysconfdir=/etc", "--disable-manpages", "--with-xz", "--with-zstd", "--with-zlib")},
		{"util-linux", "util-linux", b.utilLinux},
		{"pcre2", "pcre2", b.withoutStatic()},
		{"libsepol", "libsepol", selinuxLibrary},
		{"libselinux", "libselinux", selinuxLibrary},
		// The reference policy's build validates its file contexts with setfiles. SELinux's top Makefile, which the
		// release of one package lacks, is what would name libselinux to link.
		{"policycoreutils", "policycoreutils", b.runEach(b.makeCommand("-C", "setfiles", "setfiles", "LIBSELINUX_LDLIBS=-lselinux"), []string{"install", "-m755", "setfiles/setfiles", "/usr/sbin/setfiles"})},
		{"autoconf", "autoconf", b.autotools()},
		{"automake", "automake", b.autotools()},
		{"libtool", "libtool", b.autotools()},
		// lz4 is unsigned, so erofs-utils builds without it.
		{"erofs-utils", "erofs-utils", b.runEach([]string{"./autogen.sh"}, append(configure, "--disable-lz4", "--disable-fuse", "--with-selinux"),
			b.makeCommand(), install)},
		{"dosfstools", "dosfstools", b.autotools("--enable-compat-symlinks")},
		{"mtools", "mtools", b.autotools("--without-x")},
		{"curl", "curl", b.withoutStatic("--with-openssl", "--without-libpsl", "--disable-ldap", "--disable-docs",
			"--with-ca-bundle=/etc/ssl/certs/ca-certificates.crt")},
		{"git", "git", b.runEach(b.makeCommand(gitOptions...), append([]string{"make"}, append(gitOptions, "install")...))},
		// git verifies Caddy's tag with ssh-keygen, under keys that are all Ed25519.
		{"openssh", "openssh", b.runEach(append(configure, "--without-openssl", "--without-zlib", "--sysconfdir=/etc/ssh"),
			b.makeCommand("ssh-keygen"), []string{"install", "-m755", "ssh-keygen", "/usr/bin/ssh-keygen"})},
		{"libgpg-error", "libgpg-error", b.withoutStatic("--disable-doc")},
		{"libgcrypt", "libgcrypt", b.withoutStatic("--disable-doc")},
		{"libassuan", "libassuan", b.withoutStatic("--disable-doc")},
		{"libksba", "libksba", b.withoutStatic("--disable-doc")},
		{"npth", "npth", b.withoutStatic("--disable-doc")},
		// TOFU and keyboxd need SQLite, which is unsigned, and the build steps only verify signatures.
		{"gnupg", "gnupg", b.autotools("--sysconfdir=/etc", "--disable-doc", "--disable-tofu", "--disable-keyboxd", "--disable-sqlite", "--disable-ldap",
			"--disable-gnutls", "--disable-ntbtls", "--disable-scdaemon", "--disable-dirmngr", "--without-readline")},
	}
}

// native builds the rest into the running root, and then drops the libtool archives and links that compilers of
// another triplet look up.
func (b *builder) native() error {
	if err := b.runSteps(b.nativeSteps()); err != nil {
		return err
	}
	// kernel.org's clang takes gcc's startup files and libgcc from a directory of its own triplet.
	link := "/usr/lib/gcc/aarch64-linux-gnu"
	if _, err := os.Lstat(link); err != nil {
		if err := os.Symlink(target, link); err != nil {
			return err
		}
	}
	return removeLibtoolArchives("/usr/lib")
}
