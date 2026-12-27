package api_test

import (
	"archive/tar"
	"bytes"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/ca-x/tinybox/internal/vm"
)

func archive(t *testing.T, archs ...string) []byte {
	t.Helper()
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	var manifest []map[string]any
	files := make(map[string][]byte)
	for _, arch := range archs {
		suffix := ""
		if arch == "amd64" {
			suffix = "-amd64"
		}
		config, layer := "config"+suffix+".json", "alpine"+suffix+".tar.gz"
		manifest = append(manifest, map[string]any{"Config": config, "Layers": []string{layer}})
		for _, name := range []string{config, layer} {
			data, err := os.ReadFile(filepath.Join("../../guest", name))
			if err != nil {
				t.Fatal(err)
			}
			files[name] = data
		}
	}
	files["manifest.json"], _ = json.Marshal(manifest)
	for name, data := range files {
		if err := tw.WriteHeader(&tar.Header{Name: name, Size: int64(len(data)), Mode: 0600}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write(data); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestImageSettings(t *testing.T) {
	ctx := t.Context()
	cfg := vm.Config{Guest: "../../guest", Data: t.TempDir(), Exchange: t.TempDir(), Budget: 1024}
	if _, err := os.Stat(filepath.Join(cfg.Guest, "alpine.tar.gz")); os.IsNotExist(err) {
		t.Skip("run make guest")
	}
	open := func() *vm.Manager {
		m, err := vm.Open(ctx, cfg)
		if err != nil {
			t.Fatal(err)
		}
		return m
	}
	m := open()
	defer func() { m.Close() }()
	h := handler(t, m)
	call := func(method, path string, body []byte, want int) string {
		t.Helper()
		r := httptest.NewRequestWithContext(ctx, method, "/api/v1/"+path, bytes.NewReader(body))
		w := httptest.NewRecorder()
		if want != 401 {
			r.Header.Set("Authorization", "Bearer "+key)
		}
		h.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s %s: %d want %d: %s", method, path, w.Code, want, w.Body.String())
		}
		return w.Body.String()
	}
	read := func() vm.Fleet {
		var f vm.Fleet
		if err := json.Unmarshal([]byte(call("GET", "instances", nil, 200)), &f); err != nil {
			t.Fatal(err)
		}
		return f
	}
	pack := func(v any) []byte {
		data, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	call("POST", "images/demo", nil, 401)
	call("POST", "images/demo/pull", nil, 401)
	call("GET", "pulls/missing", nil, 401)
	call("DELETE", "pulls/missing", nil, 401)
	call("GET", "pulls/missing", nil, 404)
	call("DELETE", "pulls/missing", nil, 404)
	call("POST", "images/demo/pull", []byte(`{"reference":"http://localhost/foo"}`), 400)
	call("POST", "images/demo/pull", []byte(`{"reference":"debian:stable","platform":"linux/386"}`), 400)
	call("PUT", "settings", nil, 401)
	call("DELETE", "images/alpine", nil, 400)
	call("POST", "images/..%2fescape", []byte("x"), 400)
	call("POST", "images/demo", []byte("invalid tar"), 400)
	if response := call("POST", "images/demo?platform=linux%2Farm64", archive(t, "amd64"), 400); !strings.Contains(response, "linux/arm64") {
		t.Fatal(response)
	}
	call("POST", "instances", []byte(`{"name":"sample","image":"demo","memory_mib":256}`), 409)
	both := archive(t, "amd64", "arm64")
	call("POST", "images/auto", both, 204)
	if read().ImageInfo["auto"].Platform != "linux/arm64" {
		t.Fatal("auto should prefer ARM64")
	}
	call("DELETE", "images/auto", nil, 204)
	call("POST", "images/demo?platform=linux%2Famd64", both, 204)
	call("POST", "images/demo", nil, 409)
	p := read().Preferences
	p.HubMirror = "https://untrusted.local"
	call("PUT", "settings", pack(p), 400)
	p.HubMirror = "public.ecr.aws/docker"
	p.Budget = 768
	p.Image = "demo"
	p.Network = true
	call("PUT", "settings", pack(p), 204)
	call("PUT", "settings", pack(p), 409)
	call("DELETE", "images/demo", nil, 409)
	call("POST", "instances", []byte(`{"name":"sample","memory_mib":256}`), 201)
	f := read()
	if !slices.Equal(f.Images, []string{"alpine", "alpine:amd64", "demo"}) || f.Preferences.Revision != 2 || !f.Preferences.Network {
		t.Fatal(f)
	}
	b := f.Instances[0]
	path := "instances/" + b.ID
	b.Image = "demo"
	b.Memory = 512
	b.Autostart = true
	b.DisableExchange = true
	call("PUT", path, pack(b.Spec), 200)
	call("PUT", path, pack(b.Spec), 409)
	m.Close()
	cfg.Budget = 4096
	m = open()
	h = handler(t, m)
	f = read()
	b = f.Instances[0]
	if b.Architecture != "amd64" || f.ImageInfo["demo"].Platform != "linux/amd64" || f.Preferences.HubMirror != "public.ecr.aws/docker" {
		t.Fatal(f)
	}
	if f.Budget != 768 || f.Preferences.Image != "demo" || !b.Running || b.Image != "demo" || b.Memory != 512 || !b.DisableExchange {
		t.Fatal(f)
	}
	if _, err := os.Stat(filepath.Join(cfg.Exchange, b.ID)); !os.IsNotExist(err) {
		t.Fatal("disabled exchange mounted")
	}
	call("PUT", path, pack(b.Spec), 409)
	p = f.Preferences
	p.Image = "alpine"
	p.Budget = 256
	p.Memory = 256
	call("PUT", "settings", pack(p), 400)
	p.Budget = 512
	call("PUT", "settings", pack(p), 204)
	call("DELETE", "images/demo", nil, 409)
	call("POST", path+"/stop", nil, 200)
	call("DELETE", "images/demo", nil, 409)
	b.Image = "alpine"
	call("PUT", path, pack(b.Spec), 200)
	call("DELETE", "images/demo", nil, 204)
	if !slices.Equal(read().Images, []string{"alpine", "alpine:amd64"}) {
		t.Fatal("image still present")
	}
}
