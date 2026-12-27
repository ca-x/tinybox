package client

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	pb "github.com/ca-x/tinybox/gen/tinybox/v1"
	"github.com/coder/websocket"
	"google.golang.org/protobuf/proto"
)

type Server struct{ base, key string }

type Box struct {
	Architecture string `json:"architecture"`
	ID           string `json:"id"`
	Name         string `json:"name"`
	Image        string `json:"image"`
	Memory       int    `json:"memory_mib"`
	Running      bool   `json:"running"`
	Started      string `json:"started_at"`
}

var httpClient = &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

func New(address, key string) (Server, error) {
	u, err := url.Parse(strings.TrimSpace(address))
	if err != nil || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Path != "" && u.Path != "/") {
		return Server{}, errors.New("请输入完整的 TinyBox 服务地址，不含路径或凭据")
	}
	local := u.Hostname() == "localhost" || net.ParseIP(u.Hostname()).IsLoopback()
	if u.Scheme != "https" && !(u.Scheme == "http" && local) {
		return Server{}, errors.New("远程连接需要 HTTPS")
	}
	if strings.TrimSpace(key) == "" {
		return Server{}, errors.New("请输入访问密钥")
	}
	return Server{u.Scheme + "://" + u.Host + "/api/v1/instances", strings.TrimSpace(key)}, nil
}

func (s Server) request(ctx context.Context, method, path string, body io.Reader, dst any) error {
	ctx, done := context.WithTimeout(ctx, 45*time.Second)
	defer done()
	req, err := http.NewRequestWithContext(ctx, method, s.base+path, body)
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+s.key)
	res, err := httpClient.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return fmt.Errorf("TinyBox: %s", res.Status)
	}
	return json.NewDecoder(io.LimitReader(res.Body, 2<<20)).Decode(dst)
}

func (s Server) List(ctx context.Context) ([]Box, error) {
	var v struct{ Instances []Box }
	err := s.request(ctx, "GET", "", nil, &v)
	return v.Instances, err
}

func (s Server) Connect(ctx context.Context, b Box) (*Remote, error) {
	path := "/" + url.PathEscape(b.ID)
	if !b.Running {
		if err := s.Change(ctx, b, "start"); err != nil {
			return nil, err
		}
	}
	dial, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	c, _, err := websocket.Dial(dial, "ws"+strings.TrimPrefix(s.base, "http")+path+"/terminal", &websocket.DialOptions{HTTPClient: httpClient, HTTPHeader: http.Header{"Authorization": {"Bearer " + s.key}}})
	if err != nil {
		return nil, err
	}
	c.SetReadLimit(17 << 10)
	r := &Remote{socket: c, ctx: ctx}
	err = r.send(&pb.ClientFrame{Payload: &pb.ClientFrame_Attach{Attach: &pb.Attach{Size: &pb.Size{Cols: 100, Rows: 30}}}})
	if err == nil {
		var f *pb.ServerFrame
		f, err = r.frame(dial)
		if err == nil && (f.GetReady().GetSessionId() == "" || f.GetReady().GetOffset() != 0) {
			err = errors.New("终端握手失败")
		}
	}
	if err != nil {
		c.CloseNow()
		return nil, err
	}
	return r, nil
}

// Remote is the only NSGo terminal backend. In particular, a failed dial
// must never result in a nil Conn (which would open a local login shell).
type Remote struct {
	socket    *websocket.Conn
	ctx       context.Context
	pending   []byte
	delivered uint64
}

func (r *Remote) send(f *pb.ClientFrame) error {
	data, err := proto.Marshal(f)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(r.ctx, 10*time.Second)
	defer cancel()
	return r.socket.Write(ctx, websocket.MessageBinary, data)
}

func (r *Remote) frame(ctx context.Context) (*pb.ServerFrame, error) {
	kind, data, err := r.socket.Read(ctx)
	if err != nil {
		return nil, err
	}
	var frame pb.ServerFrame
	if kind != websocket.MessageBinary || proto.Unmarshal(data, &frame) != nil {
		return nil, errors.New("无效的终端帧")
	}
	if f := frame.GetEnd(); f != nil {
		return nil, fmt.Errorf("终端已结束：%s", f.Reason)
	}
	return &frame, nil
}

func (r *Remote) Read(b []byte) (int, error) {
	if len(b) == 0 {
		return 0, nil
	}
	if len(r.pending) == 0 {
		f, err := r.frame(r.ctx)
		if err != nil {
			return 0, err
		}
		out := f.GetOutput()
		if out == nil || out.Offset != r.delivered || len(out.Data) == 0 {
			return 0, errors.New("终端输出不连续")
		}
		r.pending = out.Data
	}
	n := copy(b, r.pending)
	r.pending = r.pending[n:]
	r.delivered += uint64(n)
	if len(r.pending) > 0 {
		return n, nil
	}
	return n, r.send(&pb.ClientFrame{Payload: &pb.ClientFrame_Consumed{Consumed: r.delivered}})
}

func (r *Remote) Write(b []byte) (int, error) {
	written := 0
	for len(b) > 0 {
		n := min(len(b), 16384)
		if err := r.send(&pb.ClientFrame{Payload: &pb.ClientFrame_Input{Input: b[:n]}}); err != nil {
			return written, err
		}
		b = b[n:]
		written += n
	}
	return written, nil
}

func (r *Remote) Resize(cols, rows int) error {
	return r.send(&pb.ClientFrame{Payload: &pb.ClientFrame_Resize{Resize: &pb.Size{Cols: uint32(max(2, min(cols, 1000))), Rows: uint32(max(1, min(rows, 500)))}}})
}

func (r *Remote) Close() error { return r.socket.Close(websocket.StatusNormalClosure, "disconnect") }

// Change reconciles the observed boot after a mutation. It never repeats a
// restart on a timeout: the first call may already have replaced the VM.
func (s Server) Change(ctx context.Context, b Box, action string) error {
	if action != "start" && action != "stop" && action != "restart" {
		return errors.New("未知操作")
	}
	var result Box
	err := s.request(ctx, "POST", "/"+url.PathEscape(b.ID)+"/"+action, nil, &result)
	list, readErr := s.List(ctx)
	if readErr != nil {
		return errors.Join(err, readErr)
	}
	for _, observed := range list {
		if observed.ID == b.ID && observed.Running == (action != "stop") && (action != "restart" || observed.Started != b.Started) {
			return nil
		}
	}
	if err != nil {
		return err
	}
	return errors.New("实例状态与预期不符，请刷新后确认")
}

type Result struct {
	Stdout   []byte `json:"stdout"`
	Stderr   []byte `json:"stderr"`
	ExitCode int    `json:"exit_code"`
}

func (s Server) Exec(ctx context.Context, b Box, argv []string) (Result, error) {
	var out Result
	data, err := json.Marshal(argv)
	if err != nil {
		return out, err
	}
	err = s.request(ctx, "POST", "/"+url.PathEscape(b.ID)+"/exec", bytes.NewReader(data), &out)
	return out, err
}
