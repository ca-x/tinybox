package vm

import (
	"bytes"
	"crypto/rand"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sergeymakinen/go-crypt/sha512"
)

func TestAccountValidation(t *testing.T) {
	for _, name := range []string{"-root", "0", "Bob", "user;true", "a:b", strings.Repeat("a", 33)} {
		if _, err := (InstanceInput{Username: &name}).shadow(); !errors.Is(err, ErrUsername) {
			t.Errorf("accepted %q", name)
		}
	}
	for _, secret := range []string{"line\nbreak", "bad\r", "\x00", strings.Repeat("a", 129)} {
		if _, err := (InstanceInput{Username: new("root"), Password: &secret}).shadow(); !errors.Is(err, ErrCredential) {
			t.Error("accepted invalid secret")
		}
	}
}

func TestGuestAccount(t *testing.T) {
	ctx := t.Context()
	cfg := Config{Guest: "../../guest", Data: t.TempDir(), Budget: 512}
	if _, err := os.Stat(filepath.Join(cfg.Guest, "alpine-amd64.tar.gz")); os.IsNotExist(err) {
		t.Skip("run make guest")
	}
	open := func() *Manager {
		m, err := Open(ctx, cfg)
		if err != nil {
			t.Fatal(err)
		}
		return m
	}
	m := open()
	defer func() { m.Close() }()
	secret := rand.Text() + " $'!:"
	s := InstanceInput{Username: new("alice"), Spec: Spec{Name: "dev", Defaults: Defaults{Image: "alpine:amd64", Memory: 256, Autostart: true}}, Password: &secret}
	box, err := m.Create(ctx, s)
	if err != nil || !box.HasPassword {
		t.Fatal(err)
	}
	if _, err = m.Change(ctx, box.ID, "start"); err != nil {
		t.Fatal(err)
	}
	check := func() {
		t.Helper()
		result, err := m.Exec(ctx, box.ID, []string{"sh", "-c", `test "$(id -u)" = 1000 && test "$(id -un)" = alice && test ! -r /etc/shadow && test "$USER:$HOME" = alice:/workspace && echo saved > owned`})
		if err != nil || result.ExitCode != 0 {
			t.Fatal("wrong guest identity", err)
		}
		// Use a privileged probe inside the test only. Neither the plaintext
		// nor the stored shadow field should appear in a response.
		probe := m.Terminal(box.ID).Machine.Command("sh", "-c", `grep '^alice:' /etc/shadow | cut -d: -f2`)
		probe.User = "0"
		out, err := probe.Output(ctx)
		hash := strings.TrimSpace(string(out))
		if err != nil || sha512.Check(hash, secret) != nil {
			t.Fatal("guest credential not initialized")
		}
		f, err := m.Fleet(ctx)
		if err != nil {
			t.Fatal(err)
		}
		data, err := json.Marshal(f)
		if err != nil || bytes.Contains(data, []byte(secret)) || bytes.Contains(data, []byte(hash)) {
			t.Fatal("credential in API snapshot")
		}
	}
	check()
	m.Close()
	m = open()
	check()
	if _, err = m.Change(ctx, box.ID, "stop"); err != nil {
		t.Fatal(err)
	}
	box, err = m.Edit(ctx, box.ID, InstanceInput{Spec: box.Spec})
	if err != nil || !box.HasPassword || box.Username != "alice" {
		t.Fatal("unrelated edit lost credentials", err)
	}
	box.Image = "alpine"
	box, err = m.Edit(ctx, box.ID, InstanceInput{Spec: box.Spec})
	if err != nil || box.HasPassword {
		t.Fatal("credential leaked to new image", err)
	}
	secret = rand.Text()
	box, err = m.Edit(ctx, box.ID, InstanceInput{Spec: box.Spec, Username: new("root"), Password: &secret})
	if err != nil || !box.HasPassword {
		t.Fatal("set root credential", err)
	}
	if _, err = m.Change(ctx, box.ID, "start"); err != nil {
		t.Fatal(err)
	}
	if _, err = m.Change(ctx, box.ID, "stop"); err != nil {
		t.Fatal(err)
	}
	empty := ""
	box, err = m.Edit(ctx, box.ID, InstanceInput{Spec: box.Spec, Password: &empty})
	if err != nil || box.HasPassword {
		t.Fatal("explicit removal failed", err)
	}
}
