// Package registry downloads a signed container image and unpacks its arm64 file system.
package registry

import (
	"archive/tar"
	"compress/gzip"
	"crypto"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net/http"
	"os"
	"path"
	"strings"
	"time"

	"build-stage/fileattributes"
)

// responseLimit bounds a manifest or signature payload, each of which is read into memory.
const responseLimit = 4 << 20

type descriptor struct {
	MediaType   string            `json:"mediaType"`
	Digest      string            `json:"digest"`
	Size        int64             `json:"size"`
	Annotations map[string]string `json:"annotations"`
	Platform    struct {
		Architecture string `json:"architecture"`
		OS           string `json:"os"`
	} `json:"platform"`
}

type manifest struct {
	Config    descriptor   `json:"config"`
	Manifests []descriptor `json:"manifests"`
	Layers    []descriptor `json:"layers"`
}

// A repository is one image repository of a registry, whose signed identity is its name and tag.
type repository struct {
	client    *http.Client
	url, name string
	key       *rsa.PublicKey
}

func digestOf(sum []byte) string { return "sha256:" + hex.EncodeToString(sum) }

func (r repository) open(endpoint string) (io.ReadCloser, error) {
	request, err := http.NewRequest("GET", r.url+endpoint, nil)
	if err != nil {
		return nil, err
	}
	request.Header.Set("Accept", "application/vnd.oci.image.index.v1+json,application/vnd.oci.image.manifest.v1+json")
	response, err := r.client.Do(request)
	if err != nil {
		return nil, err
	}
	if response.StatusCode != http.StatusOK {
		response.Body.Close()
		return nil, fmt.Errorf("The request for %s answered %s.", endpoint, response.Status)
	}
	return response.Body, nil
}

func (r repository) read(endpoint string) ([]byte, error) {
	body, err := r.open(endpoint)
	if err != nil {
		return nil, err
	}
	defer body.Close()
	data, err := io.ReadAll(io.LimitReader(body, responseLimit+1))
	if err == nil && len(data) > responseLimit {
		err = fmt.Errorf("The response for %s exceeds %d bytes.", endpoint, responseLimit)
	}
	return data, err
}

// reference is a tag or a digest.
func (r repository) signedManifest(reference, tag string) (manifest, string, error) {
	var parsed manifest
	data, err := r.read("/manifests/" + reference)
	if err != nil {
		return parsed, "", err
	}
	sum := sha256.Sum256(data)
	digest := digestOf(sum[:])
	if strings.HasPrefix(reference, "sha256:") && digest != reference {
		return parsed, "", fmt.Errorf("The manifest %s has the digest %s.", reference, digest)
	}
	// The signature is the one cosign stores under the digest's own tag, over a payload that names both.
	identity := r.name + ":" + tag
	signatureData, err := r.read("/manifests/" + strings.Replace(digest, ":", "-", 1) + ".sig")
	if err != nil {
		return parsed, "", err
	}
	var signatures manifest
	if err := json.Unmarshal(signatureData, &signatures); err != nil {
		return parsed, "", err
	}
	verified := false
	for _, layer := range signatures.Layers {
		signature, err := base64.StdEncoding.DecodeString(layer.Annotations["dev.cosignproject.cosign/signature"])
		if err != nil || layer.MediaType != "application/vnd.dev.cosign.simplesigning.v1+json" {
			continue
		}
		payload, err := r.read("/blobs/" + layer.Digest)
		if err != nil {
			return parsed, "", err
		}
		sum := sha256.Sum256(payload)
		if rsa.VerifyPKCS1v15(r.key, crypto.SHA256, sum[:], signature) != nil {
			continue
		}
		var signed struct {
			Critical struct {
				Type     string `json:"type"`
				Identity struct {
					Reference string `json:"docker-reference"`
				} `json:"identity"`
				Image struct {
					Digest string `json:"docker-manifest-digest"`
				} `json:"image"`
			} `json:"critical"`
		}
		if err := json.Unmarshal(payload, &signed); err != nil {
			return parsed, "", err
		}
		critical := signed.Critical
		if critical.Type == "cosign container image signature" && critical.Image.Digest == digest && critical.Identity.Reference == identity {
			verified = true
			break
		}
	}
	if !verified {
		return parsed, "", fmt.Errorf("The registry lacks a signature under the key that names %s as %s.", digest, identity)
	}
	return parsed, digest, json.Unmarshal(data, &parsed)
}

func (r repository) pull(tag, directory string) (environment []string, failure error) {
	index, _, err := r.signedManifest(tag, tag)
	if err != nil {
		return nil, err
	}
	var chosen *descriptor
	for _, candidate := range index.Manifests {
		if candidate.Platform.OS == "linux" && candidate.Platform.Architecture == "arm64" {
			chosen = &candidate
		}
	}
	if chosen == nil {
		return nil, errors.New("The index lacks a linux/arm64 manifest.")
	}
	image, digest, err := r.signedManifest(chosen.Digest, tag)
	if err != nil {
		return nil, err
	}
	log.Printf("The image digest %s passed verification.", digest)
	data, err := r.read("/blobs/" + image.Config.Digest)
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(data)
	if digestOf(sum[:]) != image.Config.Digest {
		return nil, fmt.Errorf("The image configuration differs from its digest %s.", image.Config.Digest)
	}
	var configuration struct {
		Config struct {
			Env []string
		} `json:"config"`
	}
	if err := json.Unmarshal(data, &configuration); err != nil {
		return nil, err
	}
	if err := os.Mkdir(directory, 0o755); err != nil {
		return nil, err
	}
	// A failure removes the directory, so that later steps see the image only when it is complete.
	defer func() {
		if failure != nil {
			failure = errors.Join(failure, os.RemoveAll(directory))
		}
	}()
	// os.Root refuses every path that leaves the directory, through a link too.
	root, err := os.OpenRoot(directory)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	// A directory takes its owner and mode after the last layer, because a read-only mode would stop later entries.
	directories := map[string]*tar.Header{}
	remove := func(name string) error {
		for target := range directories {
			if target == name || strings.HasPrefix(target, name+"/") {
				delete(directories, target)
			}
		}
		return root.RemoveAll(name)
	}
	for _, layer := range image.Layers {
		if layer.MediaType != "application/vnd.oci.image.layer.v1.tar+gzip" {
			return nil, fmt.Errorf("The package reads OCI tar+gzip layers alone, and this layer has the type %s.", layer.MediaType)
		}
		file, err := os.CreateTemp("", "layer")
		if err != nil {
			return nil, err
		}
		defer file.Close()
		if err := os.Remove(file.Name()); err != nil {
			return nil, err
		}
		body, err := r.open("/blobs/" + layer.Digest)
		if err != nil {
			return nil, err
		}
		hash := sha256.New()
		size, err := io.Copy(io.MultiWriter(file, hash), io.LimitReader(body, layer.Size+1))
		body.Close()
		if err != nil {
			return nil, err
		}
		if size != layer.Size || digestOf(hash.Sum(nil)) != layer.Digest {
			return nil, fmt.Errorf("The layer %s differs from its size or digest.", layer.Digest)
		}
		if _, err := file.Seek(0, io.SeekStart); err != nil {
			return nil, err
		}
		compressed, err := gzip.NewReader(file)
		if err != nil {
			return nil, err
		}
		entries := tar.NewReader(compressed)
		// written holds what this layer made and each directory above it, which an opaque whiteout keeps.
		written := map[string]bool{}
		for {
			header, err := entries.Next()
			if err == io.EOF {
				break
			}
			if err != nil {
				return nil, err
			}
			name := path.Clean(strings.TrimPrefix(header.Name, "/"))
			if name == "." {
				continue
			}
			parent, base := path.Dir(name), path.Base(name)
			if err := root.MkdirAll(parent, 0o755); err != nil {
				return nil, err
			}
			if base == ".wh..wh..opq" {
				var lowerEntries []string
				if err := fs.WalkDir(root.FS(), parent, func(target string, _ fs.DirEntry, err error) error {
					if err == nil && target != parent && !written[target] {
						lowerEntries = append(lowerEntries, target)
					}
					return err
				}); err != nil {
					return nil, err
				}
				for _, target := range lowerEntries {
					if err := remove(target); err != nil {
						return nil, err
					}
				}
				continue
			}
			if erased, ok := strings.CutPrefix(base, ".wh."); ok {
				if erased == "" || erased == "." || erased == ".." {
					return nil, fmt.Errorf("The whiteout %s lacks an entry name.", name)
				}
				if err := remove(path.Join(parent, erased)); err != nil {
					return nil, err
				}
				continue
			}
			for target := name; target != "." && target != ".." && target != "/"; target = path.Dir(target) {
				written[target] = true
			}
			if info, err := root.Lstat(name); err == nil && !(info.IsDir() && header.Typeflag == tar.TypeDir) {
				if err := remove(name); err != nil {
					return nil, err
				}
			}
			switch header.Typeflag {
			case tar.TypeDir:
				if err := root.Mkdir(name, 0o755); err != nil && !errors.Is(err, fs.ErrExist) {
					return nil, err
				}
				directories[name] = header
			case tar.TypeSymlink:
				if err := root.Symlink(header.Linkname, name); err != nil {
					return nil, err
				}
				if err := fileattributes.Set(root, name, header.Uid, header.Gid, header.FileInfo().Mode(), nil); err != nil {
					return nil, err
				}
			case tar.TypeLink:
				if err := root.Link(path.Clean(header.Linkname), name); err != nil {
					return nil, err
				}
			case tar.TypeReg:
				var capability []byte
				if record, ok := header.PAXRecords["SCHILY.xattr."+fileattributes.Capability]; ok {
					capability = []byte(record)
				}
				if err := fileattributes.Create(root, name, entries, header.Uid, header.Gid, header.FileInfo().Mode(), capability, header.ModTime); err != nil {
					return nil, err
				}
			default:
				log.Printf("The package skipped %s, an entry of type %c.", name, header.Typeflag)
			}
		}
		if err := file.Close(); err != nil {
			return nil, err
		}
	}
	for name, header := range directories {
		if err := fileattributes.Set(root, name, header.Uid, header.Gid, header.FileInfo().Mode(), nil); err != nil {
			return nil, err
		}
	}
	return configuration.Config.Env, nil
}

// Pull unpacks the image "registry/repository:tag", signed under the PEM public key, into a new directory,
// and returns the environment that the image's configuration states.
func Pull(image string, publicKey []byte, directory string) ([]string, error) {
	block, _ := pem.Decode(publicKey)
	if block == nil {
		return nil, errors.New("The public key lacks a PEM block.")
	}
	parsed, err := x509.ParsePKIXPublicKey(block.Bytes)
	if err != nil {
		return nil, err
	}
	key, ok := parsed.(*rsa.PublicKey)
	if !ok {
		return nil, errors.New("The key must be an RSA key.")
	}
	name, tag, _ := strings.Cut(image, ":")
	host, repositoryPath, _ := strings.Cut(name, "/")
	return (repository{&http.Client{Timeout: 15 * time.Minute}, "https://" + host + "/v2/" + repositoryPath, name, key}).pull(tag, directory)
}
