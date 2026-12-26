package pty

import (
	"context"
	"net/http"
	"time"

	pb "github.com/ca-x/tinybox/gen/tinybox/v1"
	"github.com/coder/websocket"
	"google.golang.org/protobuf/proto"
)

func read(ctx context.Context, c *websocket.Conn) *pb.ClientFrame {
	typ, b, err := c.Read(ctx)
	var f pb.ClientFrame
	if err != nil || typ != websocket.MessageBinary || proto.Unmarshal(b, &f) != nil {
		return nil
	}
	return &f
}
func send(ctx context.Context, c *websocket.Conn, f *pb.ServerFrame) error {
	data, err := proto.Marshal(f)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	return c.Write(ctx, websocket.MessageBinary, data)
}
func (p *Pool) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	c, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	defer c.CloseNow()
	c.SetReadLimit(chunk + 256)
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	init, stop := context.WithTimeout(ctx, 10*time.Second)
	a := read(init, c).GetAttach()
	stop()
	finish := func(reason string) bool {
		return send(ctx, c, &pb.ServerFrame{Payload: &pb.ServerFrame_End{End: &pb.End{Reason: reason}}}) == nil
	}
	s, sent, err := p.Attach(a)
	if err != nil {
		finish(err.Error())
		return
	}
	finished := false
	defer func() { p.Detach(s, finished) }()
	ready := &pb.Ready{SessionId: s.id, Offset: sent}
	if send(ctx, c, &pb.ServerFrame{Payload: &pb.ServerFrame_Ready{Ready: ready}}) != nil {
		return
	}
	frames := make(chan *pb.ClientFrame)
	go func() {
		defer cancel()
		for {
			f := read(ctx, c)
			if f == nil {
				return
			}
			select {
			case frames <- f:
			case <-ctx.Done():
				return
			}
		}
	}()
	heartbeat := time.NewTicker(20 * time.Second)
	defer heartbeat.Stop()
	for {
		data, done, changed := s.next(sent)
		if done {
			finished = finish("shell exited")
			return
		}
		if len(data) > 0 {
			out := &pb.Output{Offset: sent, Data: data}
			if send(ctx, c, &pb.ServerFrame{Payload: &pb.ServerFrame_Output{Output: out}}) != nil {
				return
			}
			sent += uint64(len(data))
			continue
		}
		select {
		case <-ctx.Done():
			return
		case <-changed:
		case f := <-frames:
			if s.accept(f, sent) != nil {
				finish("invalid frame or shell closed")
				return
			}
		case <-heartbeat.C:
			ping, stop := context.WithTimeout(ctx, 10*time.Second)
			err := c.Ping(ping)
			stop()
			if err != nil {
				return
			}
		}
	}
}
