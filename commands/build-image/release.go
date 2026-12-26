package main

import (
	"crypto/sha256"
	"encoding/pem"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"

	"commands"
	"commands/authenticode"
	"commands/kconfig"
)

const (
	// releaseDirectory holds one release's files on the build instance.
	releaseDirectory = "release"
	// rootfsTree is the rootfs stage's tree, which each release's image is made from.
	rootfsTree = "rootfs-tree"
	// Each kernel-toolchain container mounts the release directory at releaseMount.
	releaseMount = "/release"
)

// nextRelease returns the number after the newest of the release bucket's release directories and its latest
// object, whose signature it checks, so each release number is new.
func (b *build) nextRelease() (int, error) {
	keys, err := capture("aws", "s3api", "list-objects-v2", "--bucket", b.releaseBucket, "--query", "Contents[].Key", "--output", "text")
	if err != nil {
		return 0, err
	}
	highest := 0
	hasLatest := false
	for _, key := range strings.Fields(keys) {
		if key == "latest" {
			hasLatest = true
		} else if rest, found := strings.CutPrefix(key, "releases/"); found {
			number, _, _ := strings.Cut(rest, "/")
			release, err := strconv.Atoi(number)
			if err != nil {
				return 0, err
			}
			highest = max(highest, release)
		}
	}
	if hasLatest {
		if err := run("aws", "s3api", "get-object", "--bucket", b.releaseBucket, "--key", "latest", "published-latest"); err != nil {
			return 0, err
		}
		manifest, err := signedManifest("published-latest", imagePublicKeyFile)
		if err != nil {
			return 0, err
		}
		var release int
		found := false
		if start, ok := commands.DocumentStart(manifest); ok {
			if entries, ok := commands.ObjectEntries(manifest, start); ok {
				if position, ok := commands.EntryStart(entries, "release"); ok {
					scalar, isScalar := commands.ReadScalar(manifest, position)
					release, found = commands.ParseInteger(scalar.Text)
					found = found && isScalar
				}
			}
		}
		if !found {
			return 0, errors.New("the latest manifest holds no release number")
		}
		highest = max(highest, release)
	}
	return highest + 1, nil
}

// signedManifest returns the manifest of a latest object, a signature line followed by the manifest, once the
// signature verifies under the public key.
func signedManifest(file, publicKeyFile string) (string, error) {
	object, err := os.ReadFile(file)
	if err != nil {
		return "", err
	}
	signature, manifest, found := strings.Cut(string(object), "\n")
	if !found {
		return "", errors.New("the latest object lacks a signature line")
	}
	if err := errors.Join(os.WriteFile(file+".manifest", []byte(manifest), 0o644), os.WriteFile(file+".signature", []byte(signature+"\n"), 0o644)); err != nil {
		return "", err
	}
	return manifest, verifySignature(publicKeyFile, file+".manifest", file+".signature")
}

// releaseContainer runs the command line in a container of the image with the release directory at releaseMount and
// network access disabled.
func releaseContainer(image string, options []string, commandLine ...string) error {
	directory, err := filepath.Abs(releaseDirectory)
	if err != nil {
		return err
	}
	return run(append(append(append([]string{"podman", "run", "--rm", "--network=none", "-v", directory + ":" + releaseMount + ":Z"}, options...),
		image), commandLine...)...)
}

// releaseTool runs the erofs-verity-image that this build compiled, with network access disabled.
func releaseTool(arguments ...string) error {
	return run(append([]string{"unshare", "--net", projectBinaries + "/erofs-verity-image"}, arguments...)...)
}

// secureBootCertificate returns the DER of the certificate that the firmware trusts, which the release directory
// holds as secureboot.crt.
func secureBootCertificate() ([]byte, error) {
	encoded, err := os.ReadFile(releaseDirectory + "/secureboot.crt")
	if err != nil {
		return nil, err
	}
	block, _ := pem.Decode(encoded)
	if block == nil {
		return nil, errors.New("secureboot.crt holds no PEM block")
	}
	return block.Bytes, nil
}

// makeRelease writes the release's image, signed kernel, signed PCR policy, manifest, and latest object to the
// release directory. Each signature is checked before the build publishes it.
func (b *build) makeRelease(release int) error {
	modules, _ := filepath.Glob(kernelModulesDirectory + "/*")
	if len(modules) != 1 {
		return errors.New(kernelModulesDirectory + " holds no single kernel release")
	}
	if err := os.Mkdir(releaseDirectory, 0o755); err != nil {
		return err
	}
	kernelCommandLine, err := os.ReadFile("kernel-command-line")
	if err != nil {
		return err
	}
	if err := os.WriteFile(releaseDirectory+"/cmdline", kernelCommandLine, 0o644); err != nil {
		return err
	}
	number := strconv.Itoa(release)
	// The initramfs takes the program itself as its init, by an absolute path.
	init, err := filepath.Abs(projectBinaries + "/erofs-verity-image")
	if err != nil {
		return err
	}
	for _, step := range [][]string{
		{"initramfs", "-modules", rootfsTree + "/usr/lib/modules/" + filepath.Base(modules[0]), "-init", init, "-output", releaseDirectory + "/initramfs.cpio.gz"},
		{"make-image", "-root", rootfsTree, "-file-contexts", rootfsTree + "/etc/selinux/refpolicy/contexts/files/file_contexts", "-output", releaseDirectory + "/image", "-verity", releaseDirectory + "/verity.json"},
		{"kernel-config", "-cmdline", releaseDirectory + "/cmdline", "-verity", releaseDirectory + "/verity.json", "-release", number, "-initramfs", releaseDirectory + "/initramfs.cpio.gz", "-output", releaseDirectory + "/kernel.config"},
	} {
		if err := releaseTool(step...); err != nil {
			return err
		}
	}
	// The release's kernel is relinked into the kept tree, with the command line, the initramfs, and the build's own
	// options of kernel.config.
	tree, err := filepath.Abs(kernelTreeDirectory)
	if err != nil {
		return err
	}
	if err := kconfig.MergeFiles(kernelTreeDirectory+"/base.config", releaseDirectory+"/kernel.config", kernelTreeDirectory+"/.config"); err != nil {
		return err
	}
	for _, step := range [][]string{
		append(kconfig.MakeLLVM, "olddefconfig"),
		append(kconfig.MakeLLVM, "-j"+strconv.Itoa(runtime.NumCPU()), "Image"),
		{"cp", "arch/arm64/boot/Image", releaseMount + "/Image"},
	} {
		if err := releaseContainer(stageImage("kernel-toolchain"), []string{"-v", tree + ":/kernel-tree:Z", "-w", "/kernel-tree"}, step...); err != nil {
			return err
		}
	}
	// KMS signs the signature's attributes, and authenticode.Sign checks the result under the certificate that the
	// firmware trusts.
	certificate, err := capture("aws", "ssm", "get-parameter", "--name", b.settings["BUILD_PARAMETER_PATH"]+"secureboot-certificate", "--query", "Parameter.Value", "--output", "text")
	if err != nil {
		return err
	}
	if err := os.WriteFile(releaseDirectory+"/secureboot.crt", []byte(certificate+"\n"), 0o644); err != nil {
		return err
	}
	der, err := secureBootCertificate()
	if err != nil {
		return err
	}
	image, err := os.ReadFile(releaseDirectory + "/Image")
	if err != nil {
		return err
	}
	signed, err := authenticode.Sign(image, der, func(attributes []byte) ([]byte, error) {
		if err := os.WriteFile(releaseDirectory+"/Image.sattrs", attributes, 0o644); err != nil {
			return nil, err
		}
		if err := signWithKMS(b.key("SECUREBOOT_KEY"), rsaSigning, rawMessage, releaseDirectory+"/Image.sattrs", releaseDirectory+"/Image.sig.base64"); err != nil {
			return nil, err
		}
		return readSignature(releaseDirectory + "/Image.sig.base64")
	})
	if err != nil {
		return err
	}
	if err := os.WriteFile(releaseDirectory+"/kernel", signed, 0o644); err != nil {
		return err
	}
	if err := releaseTool("pcr-policy", "-kernel", releaseDirectory+"/kernel", "-pcr-policy", releaseDirectory+"/pcr-policy.json", "-approved-policy", releaseDirectory+"/approved"); err != nil {
		return err
	}
	if err := signWithKMS(b.key("PCR_KEY"), rsaSigning, rawMessage, releaseDirectory+"/approved", releaseDirectory+"/pcr.signature"); err != nil {
		return err
	}
	if err := verifySignature(pcrPublicKeyFile, releaseDirectory+"/approved", releaseDirectory+"/pcr.signature"); err != nil {
		return err
	}
	for _, step := range [][]string{
		{"signed-pcr-policy", "-pcr-policy", releaseDirectory + "/pcr-policy.json", "-signature", releaseDirectory + "/pcr.signature", "-public-key", rootfsTree + "/etc/" + pcrPublicKeyFile, "-output", releaseDirectory + "/signed-pcr-policy"},
		{"manifest", "-release", number, "-image", releaseDirectory + "/image", "-kernel", releaseDirectory + "/kernel", "-signed-pcr-policy", releaseDirectory + "/signed-pcr-policy", "-output", releaseDirectory + "/manifest"},
	} {
		if err := releaseTool(step...); err != nil {
			return err
		}
	}
	// A manifest of a large image exceeds the 4096 bytes that KMS signs as they are.
	manifest, err := os.ReadFile(releaseDirectory + "/manifest")
	if err != nil {
		return err
	}
	digest := sha256.Sum256(manifest)
	if err := os.WriteFile(releaseDirectory+"/manifest.digest", digest[:], 0o644); err != nil {
		return err
	}
	if err := signWithKMS(b.key("IMAGE_KEY"), ecdsaSigning, "DIGEST", releaseDirectory+"/manifest.digest", releaseDirectory+"/manifest.signature"); err != nil {
		return err
	}
	// latest verifies the signature under the image's image.pub.
	return releaseTool("latest", "-manifest", releaseDirectory+"/manifest", "-signature", releaseDirectory+"/manifest.signature",
		"-public-key", rootfsTree+"/etc/"+imagePublicKeyFile, "-output", releaseDirectory+"/latest")
}
