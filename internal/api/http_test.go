package api_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	pb "github.com/ca-x/tinybox/gen/tinybox/v1"
	"github.com/ca-x/tinybox/internal/api"
	"github.com/ca-x/tinybox/internal/client"
	"github.com/ca-x/tinybox/internal/vm"
	"github.com/coder/websocket"
	"google.golang.org/protobuf/proto"
)

const (
	key       = "test-access-token-123456"
	gateway   = "test-only-gateway-value-1234567890"
	instances = "/api/v1/instances"
)

func handler(t *testing.T, m *vm.Manager) http.Handler {
	t.Helper()
	h, err := api.New(m, fstest.MapFS{}, key, gateway)
	if err != nil {
		t.Fatal(err)
	}
	return h
}

func TestGateway(t *testing.T) {
	if _, err := api.New(nil, nil, "", ""); err == nil {
		t.Fatal("accepted no credentials")
	}
	h := handler(t, nil)
	login := func(k, origin string, want int) *http.Cookie {
		t.Helper()
		r := httptest.NewRequest("POST", "https://box.test/api/v1/login", nil)
		r.Header.Set("Origin", origin)
		r.Header.Set("X-HC-USER-ID", "owner")
		r.Header.Set("X-TinyBox-Gateway", k)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("login: got %d, want %d", w.Code, want)
		}
		if want != 204 {
			return nil
		}
		cookies := w.Result().Cookies()
		if len(cookies) != 1 {
			t.Fatal("expected session cookie")
		}
		return cookies[0]
	}
	login("", "https://box.test", 401)
	login("bad", "https://box.test", 401)
	login(gateway, "https://other.test", 403)
	c := login(gateway, "https://box.test", 204)
	if !c.HttpOnly || !c.Secure || c.SameSite != http.SameSiteStrictMode || c.Path != "/api/v1" {
		t.Fatal("unsafe cookie")
	}
	for _, path := range []string{"/api/v1/logout", instances} {
		r := httptest.NewRequest("POST", path, nil)
		r.AddCookie(c)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if path == instances && w.Code != 401 {
			t.Fatal("revoked session authorized", w.Code)
		}
	}
}

func TestGuestLifecycle(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	cfg := vm.Config{Guest: "../../guest", Data: t.TempDir(), Exchange: t.TempDir(), Budget: 512}
	if _, err := os.Stat(filepath.Join(cfg.Guest, "alpine.tar.gz")); os.IsNotExist(err) {
		t.Skip("make guest enables the real Linux integration test")
	}
	m, err := vm.Open(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if m != nil {
			m.Close()
		}
	}()
	if other, err := vm.Open(ctx, cfg); err == nil {
		other.Close()
		t.Fatal("second writer allowed")
	}
	h := handler(t, m)
	srv := httptest.NewServer(h)
	defer srv.Close()
	apiCall := func(method, suffix, body string, want int) vm.Status {
		t.Helper()
		r := httptest.NewRequestWithContext(ctx, method, instances+suffix, strings.NewReader(body))
		r.Header.Set("Authorization", "Bearer "+key)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s %s = %d, want %d: %s", method, suffix, w.Code, want, w.Body.String())
		}
		var status vm.Status
		if want < 300 {
			if err := json.Unmarshal(w.Body.Bytes(), &status); err != nil {
				t.Fatal(err)
			}
		}
		return status
	}
	apiCall("POST", "", `{"name":"../bad","memory_mib":256}`, 400)
	apiCall("POST", "", `{"name":"dev","memory_mib":256,"unexpected":1}`, 400)
	a := apiCall("POST", "", `{"name":"dev","memory_mib":256,"autostart":true}`, 201)
	apiCall("POST", "", `{"name":"dev","memory_mib":256}`, 409)
	b := apiCall("POST", "", `{"name":"测试","memory_mib":256,"image":"alpine:amd64"}`, 201)
	big := apiCall("POST", "", `{"name":"big","memory_mib":512}`, 201)
	remote, err := client.New(srv.URL, key)
	if err != nil {
		t.Fatal(err)
	}
	list, err := remote.List(ctx)
	if err != nil || len(list) != 3 || list[0].ID != a.ID {
		t.Fatal(list, err)
	}
	// The exact adapter used by NSGo must start the selected stopped guest,
	// propagate a terminal resize and handle very small reads.
	conn, err := remote.Connect(ctx, list[0])
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if err := conn.Resize(93, 32); err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(conn, "stty size; echo result-$((12+34))\r"); err != nil {
		t.Fatal(err)
	}
	var output strings.Builder
	for !strings.Contains(output.String(), "result-46") {
		var buf [5]byte
		n, err := conn.Read(buf[:])
		if err != nil {
			t.Fatal(err)
		}
		output.Write(buf[:n])
	}
	if !strings.Contains(output.String(), "32 93") {
		t.Fatal("resize missing:", output.String())
	}
	conn.Close()
	apiCall("DELETE", "/"+a.ID, "", 409)
	apiCall("POST", "/"+big.ID+"/start", "", 409)
	first := apiCall("POST", "/"+a.ID+"/start", "", 200)
	second := apiCall("POST", "/"+a.ID+"/start", "", 200)
	if !first.Running || !first.StartedAt.Equal(*second.StartedAt) {
		t.Fatal("start replaced a running guest")
	}
	exec := func(box client.Box, script string, want int) client.Result {
		t.Helper()
		res, err := remote.Exec(ctx, box, []string{"/bin/sh", "-c", script})
		if err != nil || res.ExitCode != want {
			t.Fatalf("exec %q: %d %s %s %v", script, res.ExitCode, res.Stdout, res.Stderr, err)
		}
		return res
	}
	res := exec(list[0], `echo private > project; echo cloud > /exchange/note; touch /tmp/ephemeral; printf hello; printf failure >&2; exit 7`, 7)
	if string(res.Stdout) != "hello" || string(res.Stderr) != "failure" {
		t.Fatalf("exec streams: %q, %q", res.Stdout, res.Stderr)
	}
	apiCall("POST", "/"+b.ID+"/start", "", 200)
	exec(list[0], `test "$(uname -m)" = aarch64`, 0)
	exec(list[1], `test "$(uname -m)" = x86_64`, 0)
	exec(list[1], `test ! -f project && test ! -f /exchange/note && echo other > project`, 0)
	session := testResume(t, ctx, srv.URL, a.ID)
	testLogout(t, ctx, srv.URL, a.ID)
	if err := remote.Change(ctx, client.Box{ID: a.ID, Running: true, Started: first.StartedAt.Format(time.RFC3339Nano)}, "restart"); err != nil {
		t.Fatal(err)
	}
	exec(list[0], `test "$(cat project)" = private && test "$(cat /exchange/note)" = cloud && test ! -f /tmp/ephemeral`, 0)
	_, frame := attach(t, ctx, srv.URL, a.ID, session, 0, nil)
	if frame.GetEnd().GetReason() != "session expired" {
		t.Fatal("old PTY crossed a reboot", frame)
	}
	apiCall("POST", "/"+b.ID+"/stop", "", 200)
	apiCall("DELETE", "/"+b.ID, "", 200)
	content, err := os.ReadFile(filepath.Join(cfg.Data, "workspaces", b.ID, "project"))
	if err != nil || string(content) != "other\n" {
		t.Fatal("removed workspace", err)
	}
	srv.Close()
	m.Close()
	m = nil
	m, err = vm.Open(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	restored, err := m.List(ctx)
	if err != nil || len(restored) != 2 || restored[0].ID != a.ID || !restored[0].Running || restored[1].Running {
		t.Fatal("autostart", restored, err)
	}
	res2, err := m.Exec(ctx, a.ID, []string{"cat", "project"})
	if err != nil || res2.Stdout != "private\n" {
		t.Fatal("persistent project", res2, err)
	}
}

func write(t *testing.T, ctx context.Context, c *websocket.Conn, f *pb.ClientFrame) {
	t.Helper()
	b, err := proto.Marshal(f)
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Write(ctx, websocket.MessageBinary, b); err != nil {
		t.Fatal(err)
	}
}

func read(t *testing.T, ctx context.Context, c *websocket.Conn) *pb.ServerFrame {
	t.Helper()
	typ, b, err := c.Read(ctx)
	var f pb.ServerFrame
	if err != nil || typ != websocket.MessageBinary || proto.Unmarshal(b, &f) != nil {
		t.Fatal("read WS", err)
	}
	return &f
}

func attach(t *testing.T, ctx context.Context, base, id, session string, offset uint64, cookie *http.Cookie) (*websocket.Conn, *pb.ServerFrame) {
	t.Helper()
	header := http.Header{}
	if cookie == nil {
		header.Set("Authorization", "Bearer "+key)
	} else {
		header.Set("Cookie", cookie.Name+"="+cookie.Value)
	}
	c, _, err := websocket.Dial(ctx, base+instances+"/"+id+"/terminal", &websocket.DialOptions{HTTPHeader: header})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.CloseNow() })
	write(t, ctx, c, &pb.ClientFrame{Payload: &pb.ClientFrame_Attach{Attach: &pb.Attach{SessionId: session, Offset: offset, Size: &pb.Size{Rows: 25, Cols: 80}}}})
	return c, read(t, ctx, c)
}

func testResume(t *testing.T, ctx context.Context, base, id string) string {
	t.Helper()
	c, ready := attach(t, ctx, base, id, "", 0, nil)
	sid := ready.GetReady().GetSessionId()
	if sid == "" {
		t.Fatal(ready)
	}
	_, busy := attach(t, ctx, base, id, sid, 0, nil)
	if busy.GetEnd().GetReason() != "session busy" {
		t.Fatal("duplicate writer", busy)
	}
	write(t, ctx, c, &pb.ClientFrame{Payload: &pb.ClientFrame_Input{Input: []byte("export KEEP=1729; echo before-$KEEP; sleep 0.3; echo after-$KEEP\r")}})
	var out strings.Builder
	var offset uint64
	for !strings.Contains(out.String(), "before-1729") {
		chunk := read(t, ctx, c).GetOutput()
		if chunk == nil || chunk.Offset != offset {
			t.Fatal("gap before retry")
		}
		out.Write(chunk.Data)
		offset += uint64(len(chunk.Data))
	}
	c.CloseNow() // No graceful close and no ACK: rendered offset is authoritative.
	time.Sleep(450 * time.Millisecond)
	resume, f := attach(t, ctx, base, id, sid, offset, nil)
	if f.GetReady().GetSessionId() != sid || f.GetReady().Offset != offset {
		t.Fatal("wrong resume point", f)
	}
	out.Reset()
	for !strings.Contains(out.String(), "after-1729") {
		chunk := read(t, ctx, resume).GetOutput()
		if chunk == nil || chunk.Offset != offset {
			t.Fatal("gap after retry")
		}
		out.Write(chunk.Data)
		offset += uint64(len(chunk.Data))
	}
	if strings.Contains(out.String(), "before-1729") {
		t.Fatal("replayed displayed bytes")
	}
	resume.CloseNow()
	return sid
}

func testLogout(t *testing.T, ctx context.Context, base, id string) {
	t.Helper()
	post := func(path string, cookie *http.Cookie) []*http.Cookie {
		r, _ := http.NewRequestWithContext(ctx, "POST", base+"/api/v1/"+path, nil)
		if cookie == nil {
			r.Header.Set("Authorization", "Bearer "+key)
		} else {
			r.AddCookie(cookie)
		}
		resp, err := http.DefaultClient.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != 204 {
			t.Fatal(path, resp.Status)
		}
		return resp.Cookies()
	}
	cookie := post("login", nil)[0]
	c, ready := attach(t, ctx, base, id, "", 0, cookie)
	if ready.GetReady() == nil {
		t.Fatal(ready)
	}
	post("logout", cookie)
	deadline, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	for {
		if _, _, err := c.Read(deadline); err != nil {
			if deadline.Err() != nil {
				t.Fatal("logout left an authorized terminal open")
			}
			return
		}
	}
}
