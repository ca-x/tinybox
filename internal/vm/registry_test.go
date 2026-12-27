package vm

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/goccy/go-linux/oci"
	"github.com/google/go-containerregistry/pkg/name"
	"github.com/google/go-containerregistry/pkg/registry"
	v1 "github.com/google/go-containerregistry/pkg/v1"
	"github.com/google/go-containerregistry/pkg/v1/empty"
	"github.com/google/go-containerregistry/pkg/v1/mutate"
	"github.com/google/go-containerregistry/pkg/v1/remote"
)

func TestReference(t *testing.T) {
	digest := "@sha256:" + strings.Repeat("a", 64)
	for _, tc := range []struct{ input, mirror, want string }{
		{"ubuntu:rolling", "", "index.docker.io/library/ubuntu:rolling"},
		{"archlinux", "public.ecr.aws/docker", "public.ecr.aws/docker/library/archlinux:latest"},
		{"docker.io/debian:stable", "cache.example.org", "cache.example.org/library/debian:stable"},
		{"docker://docker.io/acme/test" + digest, "cache.example.org", "cache.example.org/acme/test" + digest},
		{"https://ghcr.io/ca-x/box:SomeTag", "cache.example.org", "ghcr.io/ca-x/box:SomeTag"},
	} {
		ref, err := parseReference(tc.input, tc.mirror)
		if err != nil || ref.Name() != tc.want {
			t.Errorf("%s: got %v (%v), want %s", tc.input, ref, err, tc.want)
		}
	}
	for _, raw := range []string{"", "bad ref", "alpine:", "https://host", "http://example.org/a", "https://a:b@private.example.org/a", "localhost/a", "127.0.0.1/a", "company.local/a", "host.org:5443/image", "../x", "org/../a", "org/test?key=v", "foo#bad", "abc@sha256:a"} {
		if ref, err := parseReference(raw, ""); err == nil {
			t.Errorf("accepted %q: %v", raw, ref)
		}
	}
}

func TestRegistryNetwork(t *testing.T) {
	for _, addr := range []string{"127.0.0.1:443", "10.0.0.1:443", "169.254.169.254:443", "[::ffff:192.168.1.1]:443", "[::1]:443", "[fc00::1]:443", "100.64.0.1:443", "[64:ff9b::a00:1]:443", "1.1.1.1:80"} {
		if checkRegistryIP(addr) == nil {
			t.Errorf("allowed %s", addr)
		}
	}
	if checkRegistryIP("1.1.1.1:443") != nil {
		t.Error("blocked public IP")
	}
	// The same transport is used for redirects and registry authentication.
	for _, url := range []string{"http://example.org/token", "https://x:y@example.org/token", "https://example.org:5443/", "https://localhost/token", "https://127.0.0.1/v2/"} {
		req := httptest.NewRequest(http.MethodGet, url, nil)
		if _, err := (registryTransport{}).RoundTrip(req); !errors.Is(err, ErrReference) {
			t.Errorf("allowed %s", url)
		}
	}
	if strings.Contains(pullError(errors.New("GET signed?secret=plaintext")), "secret") {
		t.Fatal("leaked remote error")
	}
}

func TestFetchIndex(t *testing.T) {
	srv := httptest.NewServer(registry.New())
	defer srv.Close()
	ref, err := name.ParseReference(strings.TrimPrefix(srv.URL, "http://")+"/team/test:rolling", name.Insecure)
	if err != nil {
		t.Fatal(err)
	}
	var index v1.ImageIndex = empty.Index
	var armDigest v1.Hash
	for _, arch := range []string{"amd64", "arm64"} {
		img, err := mutate.ConfigFile(empty.Image, &v1.ConfigFile{OS: "linux", Architecture: arch})
		if err != nil {
			t.Fatal(err)
		}
		if arch == "arm64" {
			armDigest, err = img.Digest()
			if err != nil {
				t.Fatal(err)
			}
		}
		index = mutate.AppendManifests(index, mutate.IndexAddendum{Add: img, Descriptor: v1.Descriptor{Platform: &v1.Platform{OS: "linux", Architecture: arch}}})
	}
	if err := remote.WriteIndex(ref, index); err != nil {
		t.Fatal(err)
	}
	for _, wanted := range []oci.Platform{"", oci.LinuxAMD64} {
		var buf bytes.Buffer
		info, err := fetchImage(t.Context(), ref, wanted, srv.Client().Transport, &buf)
		if err != nil || buf.Len() == 0 || info.Reference != ref.Name() || info.Digest == "" {
			t.Fatalf("%+v: %v", info, err)
		}
		if wanted == "" {
			if info.Platform != oci.LinuxARM64 || info.Digest != armDigest.String() {
				t.Fatal(info)
			}
		} else if info.Platform != wanted {
			t.Fatal(info)
		}
	}
	_, err = fetchImage(t.Context(), ref.Context().Digest(armDigest.String()), oci.LinuxAMD64, srv.Client().Transport, io.Discard)
	if !errors.Is(err, ErrImagePlatform) {
		t.Fatal("accepted mismatched image", err)
	}
}

func TestPullCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	job := &pullJob{status: PullStatus{ID: "id", State: "pulling"}, cancel: cancel}
	m := &Manager{pulls: []*pullJob{job}}
	job.written.Store(MaxArchive)
	if _, err := (downloadWriter{job, io.Discard}).Write([]byte{1}); !errors.Is(err, errTooLarge) {
		t.Fatal(err)
	}
	if status, err := m.PullStatus("id"); err != nil || status.Bytes != MaxArchive {
		t.Fatal(status, err)
	}
	if err := m.CancelPull("id"); err != nil || !errors.Is(ctx.Err(), context.Canceled) {
		t.Fatal(err)
	}
}
