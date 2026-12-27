package pty

import (
	"context"
	"net/http"
	"sync/atomic"
	"time"

	pb "github.com/ca-x/tinybox/gen/tinybox/v1"
	"github.com/coder/websocket"
	"google.golang.org/protobuf/proto"
)

func read(ctx context.Context, c *websocket.Conn) (*pb.ClientFrame, error) {
	typ, b, err := c.Read(ctx)
	var f pb.ClientFrame
	if err != nil || typ != websocket.MessageBinary || proto.Unmarshal(b, &f) != nil {
		return nil, err
	}
	return &f, nil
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

// Ping needs an active reader to process pong frames. Don't wait for it in
// the loop that also drains the reader's application frames.
func heartbeat(ctx context.Context, c *websocket.Conn) {
	tick := time.NewTicker(20 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			ping, stop := context.WithTimeout(ctx, 10*time.Second)
			err := c.Ping(ping)
			stop()
			if err != nil {
				return
			}
		}
	}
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
	first, _ := read(init, c)
	stop()
	finish := func(reason string) bool {
		return send(ctx, c, &pb.ServerFrame{Payload: &pb.ServerFrame_End{End: &pb.End{Reason: reason}}}) == nil
	}
	s, sent, err := p.Attach(first.GetAttach())
	if err != nil {
		finish(err.Error())
		return
	}
	var normalClose atomic.Bool
	finished := false
	defer func() { p.Detach(s, finished || normalClose.Load() || r.Context().Err() != nil) }()
	ready := &pb.Ready{SessionId: s.id, Offset: sent}
	if send(ctx, c, &pb.ServerFrame{Payload: &pb.ServerFrame_Ready{Ready: ready}}) != nil {
		return
	}
	frames := make(chan *pb.ClientFrame)
	go func() {
		defer cancel()
		for {
			f, err := read(ctx, c)
			if f == nil {
				// Code 1000 means the user left deliberately. Transport failure
				// instead leaves the lease available for a short reconnect.
				normalClose.Store(websocket.CloseStatus(err) == websocket.StatusNormalClosure)
				return
			}
			select {
			case frames <- f:
			case <-ctx.Done():
				return
			}
		}
	}()
	go func() { defer cancel(); heartbeat(ctx, c) }()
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
		case <-s.closed:
			return
		case <-changed:
		case f := <-frames:
			if err := s.accept(f, sent); err != nil {
				finish(err.Error())
				finished = true
				return
			}
		}
	}
}
