package pty

import (
	"bytes"
	"testing"
	"time"

	pb "github.com/ca-x/tinybox/gen/tinybox/v1"
)

func TestWindowAndBackpressure(t *testing.T) {
	s := &Session{changed: make(chan struct{}), attached: true}
	if n, err := s.Write(make([]byte, retention)); n != retention || err != nil {
		t.Fatal(n, err)
	}
	sent := uint64(0)
	for sent < window {
		b, _, _ := s.next(sent)
		if len(b) != chunk {
			t.Fatalf("short chunk %d", len(b))
		}
		sent += uint64(len(b))
	}
	if b, _, _ := s.next(sent); b != nil {
		t.Fatal("sent beyond unacknowledged window")
	}
	ack := func(n uint64) error {
		return s.accept(&pb.ClientFrame{Payload: &pb.ClientFrame_Consumed{Consumed: n}}, sent)
	}
	if ack(sent+1) == nil {
		t.Fatal("accepted ack beyond sent offset")
	}
	done := make(chan error, 1)
	go func() { _, err := s.Write([]byte("more")); done <- err }()
	select {
	case <-done:
		t.Fatal("overwrote unconsumed bytes")
	case <-time.After(15 * time.Millisecond):
	}
	if ack(4) != nil || ack(3) == nil {
		t.Fatal("invalid ack ordering")
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("writer still blocked")
	}
	if b, _, _ := s.next(sent); len(b) != 4 {
		t.Fatalf("window credit = %d", len(b))
	}
}

func TestDetachedTail(t *testing.T) {
	s := &Session{changed: make(chan struct{})}
	data := bytes.Repeat([]byte("xyz0123456789"), 50000)
	if n, err := s.Write(data); n != len(data) || err != nil {
		t.Fatal(n, err)
	}
	if s.start != uint64(len(data)-retention) {
		t.Fatal(s.start)
	}
	s.ack = s.start
	var tail []byte
	for s.ack < s.end {
		b, _, _ := s.next(s.ack)
		if len(b) == 0 {
			t.Fatal("empty chunk")
		}
		tail = append(tail, b...)
		s.ack += uint64(len(b))
	}
	if !bytes.Equal(tail, data[len(data)-retention:]) {
		t.Fatal("wrapped ring bytes differ")
	}
}
