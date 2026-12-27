package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/nsgotest"
)

func TestMain(m *testing.M) { nsgotest.Main(m) }

func TestDesktopLogin(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/instances" || r.Header.Get("Authorization") != "Bearer desktop-test-key" {
			w.WriteHeader(401)
			return
		}
		fmt.Fprint(w, `{"instances":[{"id":"dev","name":"alpine","memory_mib":256,"running":true}]}`)
	}))
	defer srv.Close()
	app := nsgotest.Start(t, Root, nsgotest.Size(980, 680))
	app.Press("id:load")
	app.WaitFor("text:请输入访问密钥", time.Second)
	app.Clear("id:address")
	app.Type("id:address", srv.URL)
	app.Type("id:key", "desktop-test-key")
	app.Press("id:load")
	app.WaitFor("text:alpine", 3*time.Second)
	app.Press("id:connect-dev")
	// A refused WebSocket must keep the list, never open a local shell.
	app.WaitForGone("text:正在连接 alpine…", 3*time.Second)
	app.WaitFor("text:连接终端", time.Second)
	if app.Exists("text:已连接") {
		t.Fatal("opened terminal despite rejected handshake")
	}
	app.Clear("id:key")
	app.WaitForGone("text:alpine", time.Second)
}

// Opt in with a disposable local service and a running instance. The remote
// shell exits through keystrokes handled by the real NSGo terminal view.
func TestRemoteShell(t *testing.T) {
	id := os.Getenv("TINYBOX_TEST_ID")
	if id == "" {
		t.Skip("set TINYBOX_TEST_ID, TINYBOX_TEST_URL and TINYBOX_TEST_TOKEN to run against a test service")
	}
	app := nsgotest.Start(t, Root, nsgotest.Size(980, 680))
	app.Clear("id:address")
	app.Type("id:address", os.Getenv("TINYBOX_TEST_URL"))
	app.Type("id:key", os.Getenv("TINYBOX_TEST_TOKEN"))
	app.Press("id:load")
	app.WaitFor("id:connect-"+id, 5*time.Second)
	app.Press("id:connect-" + id)
	app.WaitFor("text:已连接", 10*time.Second)
	for _, k := range []string{"e", "x", "i", "t", "Return"} {
		app.Key(k)
	}
	app.WaitFor("text:会话结束", 5*time.Second)
	app.Press("text:断开并返回")
	app.WaitFor("id:load", 5*time.Second)
}
