package registry

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

type entry struct {
	name, link, content string
	typeflag            byte
}

func tarGzip(entries ...entry) []byte {
	var archive bytes.Buffer
	compressor := gzip.NewWriter(&archive)
	writer := tar.NewWriter(compressor)
	for _, member := range entries {
		writer.WriteHeader(&tar.Header{Name: member.name, Linkname: member.link, Typeflag: member.typeflag, Size: int64(len(member.content)), Mode: 0o755})
		writer.Write([]byte(member.content))
	}
	writer.Close()
	compressor.Close()
	return archive.Bytes()
}

var key, _ = rsa.GenerateKey(rand.Reader, 2048)

// pullFrom serves an image whose signatures signer makes over the digest and identity that sign returns,
// and pulls it trusting key.
func pullFrom(t *testing.T, signer *rsa.PrivateKey, sign func(digest string) (string, string), corrupt bool, layers ...[]byte) (string, error) {
	files := map[string][]byte{}
	add := func(data []byte) descriptor {
		sum := sha256.Sum256(data)
		blob := descriptor{Digest: digestOf(sum[:]), Size: int64(len(data))}
		files["/blobs/"+blob.Digest], files["/manifests/"+blob.Digest] = data, data
		return blob
	}
	signFor := func(subject string) {
		digest, identity := sign(subject)
		payload := fmt.Appendf(nil, `{"critical":{"identity":{"docker-reference":%q},"image":{"docker-manifest-digest":%q},"type":"cosign container image signature"}}`, identity, digest)
		sum := sha256.Sum256(payload)
		signature, _ := rsa.SignPKCS1v15(nil, signer, crypto.SHA256, sum[:])
		blob := add(payload)
		blob.MediaType = "application/vnd.dev.cosign.simplesigning.v1+json"
		blob.Annotations = map[string]string{"dev.cosignproject.cosign/signature": base64.StdEncoding.EncodeToString(signature)}
		data, _ := json.Marshal(manifest{Layers: []descriptor{blob}})
		files["/manifests/"+strings.Replace(subject, ":", "-", 1)+".sig"] = data
	}
	var image manifest
	for _, data := range layers {
		blob := add(data)
		blob.MediaType = "application/vnd.oci.image.layer.v1.tar+gzip"
		image.Layers = append(image.Layers, blob)
		if corrupt {
			files["/blobs/"+blob.Digest] = append([]byte{}, tarGzip(entry{name: "other", typeflag: tar.TypeReg})...)
		}
	}
	image.Config = add([]byte(`{"config":{"Env":["A=1"]}}`))
	data, _ := json.Marshal(image)
	platformImage := add(data)
	platformImage.Platform.OS, platformImage.Platform.Architecture = "linux", "arm64"
	signFor(platformImage.Digest)
	index, _ := json.Marshal(manifest{Manifests: []descriptor{platformImage}})
	files["/manifests/latest"] = index
	signFor(add(index).Digest)
	server := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		if data, ok := files[request.URL.Path]; ok {
			response.Write(data)
		} else {
			http.NotFound(response, request)
		}
	}))
	t.Cleanup(server.Close)
	directory := filepath.Join(t.TempDir(), "tree")
	environment, err := repository{server.Client(), server.URL, "example/image", &key.PublicKey}.pull("latest", directory)
	if err == nil && !slices.Equal(environment, []string{"A=1"}) {
		t.Errorf("The environment is %q, and the image states A=1.", environment)
	}
	return directory, err
}

func signsDigestAndTag(digest string) (string, string) { return digest, "example/image:latest" }

func TestPullAppliesLayers(t *testing.T) {
	directory, err := pullFrom(t, key, signsDigestAndTag, false,
		tarGzip(entry{name: "a/", typeflag: tar.TypeDir}, entry{name: "a/gone", typeflag: tar.TypeReg}, entry{name: "a/kept", content: "1", typeflag: tar.TypeReg},
			entry{name: "b/", typeflag: tar.TypeDir}, entry{name: "b/old", typeflag: tar.TypeReg}, entry{name: "b/c/old", typeflag: tar.TypeReg}),
		tarGzip(entry{name: "a/.wh.gone", typeflag: tar.TypeReg}, entry{name: "b/new", typeflag: tar.TypeReg}, entry{name: "b/c/new", typeflag: tar.TypeReg}, entry{name: "b/.wh..wh..opq", typeflag: tar.TypeReg}))
	if err != nil {
		t.Fatal(err)
	}
	for name, present := range map[string]bool{"a/gone": false, "a/kept": true, "b/old": false, "b/new": true, "b/c/old": false, "b/c/new": true} {
		if _, err := os.Lstat(filepath.Join(directory, name)); (err == nil) != present {
			t.Errorf("%s: present %v, want %v", name, err == nil, present)
		}
	}
}

func TestPullRefuses(t *testing.T) {
	plain := tarGzip(entry{name: "f", typeflag: tar.TypeReg})
	outside := t.TempDir()
	cases := map[string]struct {
		sign    func(string) (string, string)
		corrupt bool
		layer   []byte
	}{
		"another digest":      {func(string) (string, string) { return "sha256:00", "example/image:latest" }, false, plain},
		"another identity":    {func(digest string) (string, string) { return digest, "example/image:old" }, false, plain},
		"a changed blob":      {signsDigestAndTag, true, plain},
		"a parent path":       {signsDigestAndTag, false, tarGzip(entry{name: "../escape", typeflag: tar.TypeReg})},
		"a link outside":      {signsDigestAndTag, false, tarGzip(entry{name: "l", link: outside, typeflag: tar.TypeSymlink}, entry{name: "l/escape", typeflag: tar.TypeReg})},
		"a hard link archive": {signsDigestAndTag, false, tarGzip(entry{name: "h", link: "../../etc/passwd", typeflag: tar.TypeLink})},
	}
	for name, refused := range cases {
		directory, err := pullFrom(t, key, refused.sign, refused.corrupt, refused.layer)
		if _, statError := os.Lstat(directory); !os.IsNotExist(statError) {
			t.Errorf("%s: the directory remains", name)
		}
		if err == nil {
			t.Errorf("%s: pull succeeded", name)
		}
		t.Logf("%s: %v", name, err)
	}
	if entries, _ := os.ReadDir(outside); len(entries) != 0 {
		t.Error("a file landed outside the directory")
	}
	other, _ := rsa.GenerateKey(rand.Reader, 2048)
	_, err := pullFrom(t, other, signsDigestAndTag, false, plain)
	if err == nil {
		t.Error("another key: pull succeeded")
	}
	t.Logf("another key: %v", err)
}
