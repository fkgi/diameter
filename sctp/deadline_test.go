package sctp

import (
	"testing"
	"time"
)

func TestSCTPConnDeadlineChannels(t *testing.T) {
	conn := &SCTPConn{
		wDeadline: make(chan time.Time, 1),
		rDeadline: make(chan time.Time, 1),
	}
	conn.wDeadline <- time.Time{}
	conn.rDeadline <- time.Time{}

	readDeadline := time.Unix(100, 0)
	if err := conn.SetReadDeadline(readDeadline); err != nil {
		t.Fatalf("SetReadDeadline: %v", err)
	}
	if got := <-conn.rDeadline; !got.Equal(readDeadline) {
		t.Errorf("read deadline = %v, want %v", got, readDeadline)
	}
	conn.rDeadline <- readDeadline

	writeDeadline := time.Unix(200, 0)
	if err := conn.SetWriteDeadline(writeDeadline); err != nil {
		t.Fatalf("SetWriteDeadline: %v", err)
	}
	if got := <-conn.wDeadline; !got.Equal(writeDeadline) {
		t.Errorf("write deadline = %v, want %v", got, writeDeadline)
	}
	conn.wDeadline <- writeDeadline

	deadline := time.Unix(300, 0)
	if err := conn.SetDeadline(deadline); err != nil {
		t.Fatalf("SetDeadline: %v", err)
	}
	if got := <-conn.rDeadline; !got.Equal(deadline) {
		t.Errorf("read deadline after SetDeadline = %v, want %v", got, deadline)
	}
	if got := <-conn.wDeadline; !got.Equal(deadline) {
		t.Errorf("write deadline after SetDeadline = %v, want %v", got, deadline)
	}
}
