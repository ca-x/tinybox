// Package pty owns guest terminals. A session never outlives its machine.
package pty

import (
	"context"
	"crypto/rand"
	"errors"
	"io"
	"sync"
	"time"

	pb "github.com/ca-x/tinybox/gen/tinybox/v1"
	linux "github.com/goccy/go-linux"
)

const (
	retention = 256 << 10
	window    = 64 << 10
	chunk     = 16 << 10
	grace     = 2 * time.Minute
)

// Pool is per boot, not per instance name. There is one writer lease per PTY.
type Pool struct {
	Machine  *linux.Machine
	mu       sync.Mutex
	sessions map[string]*Session
	closed   bool
}

type Session struct {
	id     string
	cmd    *linux.Cmd
	in     io.WriteCloser
	input  chan *pb.ClientFrame
	closed chan struct{}
	timer  *time.Timer // guarded by Pool.mu

	mu              sync.Mutex
	changed         chan struct{}
	attached, ended bool
	start, end, ack uint64
	buf             [retention]byte
}

func valid(size *pb.Size) bool {
	return size.GetCols() >= 2 && size.GetCols() <= 1000 && size.GetRows() >= 1 && size.GetRows() <= 500
}

func (p *Pool) Attach(a *pb.Attach) (*Session, uint64, error) {
	if a == nil || !valid(a.Size) {
		return nil, 0, errors.New("invalid size")
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return nil, 0, errors.New("instance stopped")
	}
	if a.SessionId != "" {
		s := p.sessions[a.SessionId]
		if s == nil {
			return nil, 0, errors.New("session expired")
		}
		s.mu.Lock()
		if s.attached {
			s.mu.Unlock()
			return nil, 0, errors.New("session busy")
		}
		if a.Offset > s.end {
			s.mu.Unlock()
			return nil, 0, errors.New("invalid offset")
		}
		s.attached = true
		s.ack = max(a.Offset, s.start)
		offset := s.ack
		s.mu.Unlock()
		s.timer.Stop()
		s.timer = nil
		_ = s.enqueue(&pb.ClientFrame{Payload: &pb.ClientFrame_Resize{Resize: a.Size}})
		return s, offset, nil
	}
	if a.Offset != 0 {
		return nil, 0, errors.New("invalid offset")
	}
	if len(p.sessions) >= 8 {
		return nil, 0, errors.New("terminal limit reached")
	}
	if p.sessions == nil {
		p.sessions = make(map[string]*Session)
	}
	cmd := p.Machine.Command("/bin/sh", "-i")
	cmd.Terminal = &linux.Terminal{Rows: int(a.Size.Rows), Cols: int(a.Size.Cols)}
	input, err := cmd.StdinPipe()
	if err != nil {
		return nil, 0, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	s := &Session{
		id: rand.Text(), cmd: cmd, in: input, attached: true,
		input: make(chan *pb.ClientFrame, 64), closed: make(chan struct{}), changed: make(chan struct{}),
	}
	cmd.Stdout = s
	if err := cmd.Start(ctx); err != nil {
		input.Close()
		return nil, 0, errors.New("guest shell failed")
	}
	p.sessions[s.id] = s
	go s.forwardInput()
	go func() {
		_ = cmd.Wait()
		input.Close()
		s.mu.Lock()
		s.ended = true
		s.notify()
		s.mu.Unlock()
	}()
	return s, 0, nil
}

// Release once, when removed from Pool.sessions. Cmd.Start's context is
// only for startup; cancelling it does not stop a running interactive shell.
func (s *Session) release() {
	close(s.closed)
	s.in.Close()
	go func() { _ = s.cmd.Signal(linux.SIGHUP) }()
}

// A guest can stop reading stdin. Never let that block ACKs, output, or
// connection teardown. The queue holds at most 64 x 16 KiB of input.
func (s *Session) forwardInput() {
	for {
		select {
		case <-s.closed:
			return
		case frame := <-s.input:
			if size := frame.GetResize(); size != nil {
				_ = s.cmd.Resize(int(size.Rows), int(size.Cols))
			} else if _, err := s.in.Write(frame.GetInput()); err != nil {
				return
			}
		}
	}
}

func (s *Session) enqueue(frame *pb.ClientFrame) error {
	select {
	case s.input <- frame:
		return nil
	default:
		return errors.New("terminal input queue full")
	}
}

func (p *Pool) Detach(s *Session, finished bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.sessions[s.id] != s {
		return
	}
	s.mu.Lock()
	s.attached = false
	s.notify()
	s.mu.Unlock()
	if finished {
		delete(p.sessions, s.id)
		s.release()
		return
	}
	var timer *time.Timer
	timer = time.AfterFunc(grace, func() {
		p.mu.Lock()
		defer p.mu.Unlock()
		if s.timer == timer && p.sessions[s.id] == s {
			delete(p.sessions, s.id)
			s.release()
		}
	})
	s.timer = timer
}

func (p *Pool) Close() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.closed = true
	for _, s := range p.sessions {
		if s.timer != nil {
			s.timer.Stop()
		}
		s.mu.Lock()
		s.ended = true
		s.notify()
		s.mu.Unlock()
		s.release()
	}
	clear(p.sessions)
}

func (s *Session) notify() { close(s.changed); s.changed = make(chan struct{}) }

// Write backpressures the live PTY rather than silently dropping unacknowledged
// bytes. While detached the shell can continue and only the tail is retained.
func (s *Session) Write(data []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for len(data) > 0 {
		if s.ended {
			return n, io.ErrClosedPipe
		}
		limit := retention
		if s.attached {
			limit -= int(s.end - s.ack)
		}
		if limit == 0 {
			ch := s.changed
			s.mu.Unlock()
			<-ch
			s.mu.Lock()
			continue
		}
		k := copy(s.buf[s.end%retention:], data[:min(limit, len(data))])
		s.end += uint64(k)
		n += k
		data = data[k:]
		if s.end > retention {
			s.start = s.end - retention
		}
		s.notify()
	}
	return n, nil
}

func (s *Session) next(offset uint64) ([]byte, bool, <-chan struct{}) {
	s.mu.Lock()
	defer s.mu.Unlock()
	size := min(s.end-offset, chunk, window-(offset-s.ack))
	if size == 0 {
		return nil, s.ended && offset == s.end, s.changed
	}
	b := make([]byte, size)
	n := copy(b, s.buf[offset%retention:])
	copy(b[n:], s.buf[:])
	return b, false, s.changed
}

func (s *Session) accept(frame *pb.ClientFrame, sent uint64) error {
	switch f := frame.Payload.(type) {
	case *pb.ClientFrame_Input:
		if len(f.Input) > 0 && len(f.Input) <= chunk {
			return s.enqueue(frame)
		}
	case *pb.ClientFrame_Resize:
		if valid(f.Resize) {
			return s.enqueue(frame)
		}
	case *pb.ClientFrame_Consumed:
		s.mu.Lock()
		defer s.mu.Unlock()
		if f.Consumed >= s.ack && f.Consumed <= sent {
			s.ack = f.Consumed
			s.notify()
			return nil
		}
	}
	return errors.New("invalid terminal frame")
}
