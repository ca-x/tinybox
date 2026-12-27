package vm

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"regexp"
	"strings"
	"syscall"
	"time"

	guestnet "github.com/goccy/go-linux/net"
	"github.com/goccy/go-linux/oci"
	"github.com/google/go-containerregistry/pkg/authn"
	"github.com/google/go-containerregistry/pkg/name"
	v1 "github.com/google/go-containerregistry/pkg/v1"
	"github.com/google/go-containerregistry/pkg/v1/remote"
	"github.com/google/go-containerregistry/pkg/v1/tarball"
)

var (
	ErrReference = errors.New("请输入公开 OCI 镜像地址，如 ubuntu:rolling 或 ghcr.io/组织/镜像:标签，不接受凭据、内网或非 HTTPS 地址")
	ErrMirror    = errors.New("请填写公网镜像源域名或域名/前缀，不含协议、端口或凭据")
	errTooLarge  = errors.New("镜像归档超过 512 MiB，请尝试精简版镜像")
	hostPattern  = regexp.MustCompile(`^([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z]{2,63}$`)
	repoPattern  = regexp.MustCompile(`^[a-z0-9]+(([._]|__|-+)[a-z0-9]+)*$`)
)

func validMirror(s string) bool {
	parts := strings.Split(s, "/")
	if len(s) > 253 || !hostPattern.MatchString(parts[0]) || strings.HasSuffix(parts[0], ".local") || strings.HasSuffix(parts[0], ".localhost") {
		return false
	}
	for _, part := range parts[1:] {
		if !repoPattern.MatchString(part) {
			return false
		}
	}
	return true
}

// Interpret short names exactly like Docker. A user-selected mirror applies to
// Docker Hub only; never send another registry's reference to the mirror.
func parseReference(raw, mirror string) (name.Reference, error) {
	s := strings.TrimSpace(raw)
	if strings.HasPrefix(s, "https://") || strings.HasPrefix(s, "docker://") {
		_, s, _ = strings.Cut(s, "://")
		host, _, ok := strings.Cut(s, "/")
		if !ok || !validMirror(host) {
			return nil, ErrReference
		}
	}
	if s == "" || strings.HasSuffix(s, ":") || len(s) > 512 || strings.ContainsAny(s, "?#\\% \t\r\n") || strings.Contains(s, "//") {
		return nil, ErrReference
	}
	ref, err := name.ParseReference(s)
	if err != nil || !validMirror(ref.Context().Name()) || ref.Context().Registry.Scheme() != "https" {
		return nil, ErrReference
	}
	if mirror != "" && ref.Context().RegistryStr() == name.DefaultRegistry {
		if !validMirror(mirror) {
			return nil, ErrMirror
		}
		ref, err = name.ParseReference(mirror + strings.TrimPrefix(ref.Name(), name.DefaultRegistry))
		if err != nil {
			return nil, ErrReference
		}
	}
	return ref, nil
}

// Check the numeric address supplied to the socket, not a prior DNS answer.
// This applies to registry requests, Bearer challenges, and all CDN redirects.
func checkRegistryIP(address string) error {
	a, err := netip.ParseAddrPort(address)
	if err != nil || a.Port() != 443 {
		return ErrReference
	}
	ip := a.Addr().Unmap()
	if guestnet.IsPrivate(ip) || ip.Zone() != "" {
		return ErrReference
	}
	for _, p := range deniedRanges {
		if p.Contains(ip) {
			return ErrReference
		}
	}
	return nil
}

var deniedRanges = []netip.Prefix{
	netip.MustParsePrefix("198.18.0.0/15"), netip.MustParsePrefix("192.0.2.0/24"),
	netip.MustParsePrefix("198.51.100.0/24"), netip.MustParsePrefix("203.0.113.0/24"),
	netip.MustParsePrefix("64:ff9b::/96"), netip.MustParsePrefix("64:ff9b:1::/48"),
	netip.MustParsePrefix("2001:db8::/32"), netip.MustParsePrefix("2002::/16"),
}

type registryTransport struct{ *http.Transport }

func (t registryTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	u := req.URL
	if u.Scheme != "https" || u.User != nil || (u.Port() != "" && u.Port() != "443") || !validMirror(strings.ToLower(u.Hostname())) {
		return nil, ErrReference
	}
	return t.Transport.RoundTrip(req)
}
func newRegistryTransport() registryTransport {
	d := net.Dialer{Timeout: 12 * time.Second, Control: func(_, address string, _ syscall.RawConn) error { return checkRegistryIP(address) }}
	return registryTransport{&http.Transport{DialContext: d.DialContext, TLSHandshakeTimeout: 15 * time.Second, ResponseHeaderTimeout: 35 * time.Second, IdleConnTimeout: 30 * time.Second, MaxResponseHeaderBytes: 1 << 20, DisableCompression: true}}
}

// Select a single variant from the index and pin it to its manifest digest.
// A single-image tag also requires checking the actual configuration, since a
// registry need not enforce the client's requested platform.
func fetchImage(ctx context.Context, ref name.Reference, wanted oci.Platform, rt http.RoundTripper, out io.Writer) (ImageInfo, error) {
	opts := []remote.Option{remote.WithContext(ctx), remote.WithTransport(rt), remote.WithAuth(authn.Anonymous)}
	desc, err := remote.Get(ref, opts...)
	if err != nil {
		return ImageInfo{}, err
	}
	if desc.MediaType.IsIndex() {
		idx, err := desc.ImageIndex()
		if err != nil {
			return ImageInfo{}, err
		}
		manifest, err := idx.IndexManifest()
		if err != nil {
			return ImageInfo{}, err
		}
		var selected *v1.Descriptor
		for _, arch := range []string{"arm64", "amd64"} {
			if wanted != "" && string(wanted) != "linux/"+arch {
				continue
			}
			for i, d := range manifest.Manifests {
				if d.MediaType.IsImage() && d.Platform != nil && d.Platform.OS == "linux" && d.Platform.Architecture == arch {
					selected = &manifest.Manifests[i]
					break
				}
			}
			if selected != nil {
				break
			}
		}
		if selected == nil {
			return ImageInfo{}, ErrImagePlatform
		}
		wanted = oci.Platform("linux/" + selected.Platform.Architecture)
		desc, err = remote.Get(ref.Context().Digest(selected.Digest.String()), opts...)
		if err != nil {
			return ImageInfo{}, err
		}
	}
	if !desc.MediaType.IsImage() {
		return ImageInfo{}, ErrImagePlatform
	}
	img, err := desc.Image()
	if err != nil {
		return ImageInfo{}, err
	}
	manifest, err := img.Manifest()
	if err != nil {
		return ImageInfo{}, err
	}
	if manifest.Config.Size < 1 || manifest.Config.Size > 4<<20 || len(manifest.Layers) > 256 {
		return ImageInfo{}, ErrImageArchive
	}
	cfg, err := img.ConfigFile()
	if err != nil {
		return ImageInfo{}, err
	}
	platform := oci.Platform(cfg.OS + "/" + cfg.Architecture)
	if !validPlatform(platform) || wanted != "" && wanted != platform {
		return ImageInfo{}, ErrImagePlatform
	}
	digest, err := img.Digest()
	if err != nil {
		return ImageInfo{}, err
	}
	size := manifest.Config.Size
	for _, layer := range manifest.Layers {
		if layer.Size < 0 || layer.Size > MaxArchive-size {
			return ImageInfo{}, errTooLarge
		}
		size += layer.Size
	}
	if err = tarball.Write(ref, img, out); err != nil {
		return ImageInfo{}, err
	}
	return ImageInfo{Platform: platform, Reference: ref.Name(), Digest: digest.String()}, nil
}
