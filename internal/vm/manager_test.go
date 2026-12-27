package vm

import (
	"crypto/rand"
	"net/netip"
	"os"
	"path/filepath"
	"testing"

	guestnet "github.com/goccy/go-linux/net"
)

func TestMountRequiresRealDirectory(t *testing.T) {
	root := t.TempDir()
	id := rand.Text()
	if err := os.Symlink(t.TempDir(), filepath.Join(root, id)); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"..", "../workspaces", id} {
		if dir, err := mount(root, name); err == nil {
			dir.Close()
			t.Errorf("accepted %q", name)
		}
	}
	if dir, err := mount(filepath.Join(root, id), rand.Text()); err == nil {
		dir.Close()
		t.Fatal("accepted linked exchange root")
	}
}

func TestPermitWeb(t *testing.T) {
	to := guestnet.Destination{Names: []string{"example.org"}}
	if !permitWeb(t.Context(), to) {
		t.Fatal("expected DNS lookup to be allowed")
	}
	for _, tc := range []struct {
		network, ip string
		port        uint16
		want        bool
	}{
		{"tcp", "1.1.1.1", 443, true},
		{"tcp", "1.1.1.1", 80, true},
		{"udp", "1.1.1.1", 443, false},
		{"tcp", "1.1.1.1", 22, false},
		{"tcp", "127.0.0.1", 80, false},
		{"tcp", "10.0.0.1", 80, false},
		{"tcp", "169.254.169.254", 80, false},
		{"tcp", "::ffff:192.168.0.1", 443, false},
	} {
		to.Network, to.Addr, to.Port = tc.network, netip.MustParseAddr(tc.ip), tc.port
		if permitWeb(t.Context(), to) != tc.want {
			t.Errorf("unexpected decision: %+v", to)
		}
	}
}
