package sctp

import (
	"errors"
	"syscall"
	"testing"
)

func TestSCTPConstructorsRejectMissingAddresses(t *testing.T) {
	for _, tt := range []struct {
		name string
		call func() error
	}{
		{"nil dialer address", func() error { _, err := NewDialer(nil); return err }},
		{"empty dialer address", func() error { _, err := NewDialer(&SCTPAddr{}); return err }},
		{"nil listener address", func() error { _, err := ListenSCTP(nil); return err }},
		{"empty listener address", func() error { _, err := ListenSCTP(&SCTPAddr{}); return err }},
		{"nil dial local address", func() error { _, err := DialSCTP(nil, nil); return err }},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if err := tt.call(); err == nil {
				t.Fatal("constructor accepted a missing address")
			}
		})
	}
}

func TestDialRejectsNilRemoteAddress(t *testing.T) {
	d := &Dialer{sock: -1}
	conn, err := d.Dial(nil)
	if err == nil {
		t.Fatal("Dial(nil) succeeded")
	}
	if conn == nil {
		t.Fatal("Dial(nil) returned a nil connection alongside the error")
	}
	if conn.wDeadline == nil || conn.rDeadline == nil {
		t.Fatal("Dial(nil) did not initialize deadline channels")
	}
	if got := <-conn.wDeadline; !got.IsZero() {
		t.Fatalf("initial write deadline = %v, want zero", got)
	}
	if got := <-conn.rDeadline; !got.IsZero() {
		t.Fatalf("initial read deadline = %v, want zero", got)
	}
}

func TestSCTPConnReportsClosedSocketErrors(t *testing.T) {
	conn := &SCTPConn{sock: -1}
	if _, err := conn.Read(make([]byte, 8)); err == nil {
		t.Fatal("Read on invalid socket succeeded")
	}
	if _, err := conn.Write([]byte("data")); err == nil {
		t.Fatal("Write on invalid socket succeeded")
	}
	if err := conn.Close(); err == nil {
		t.Fatal("Close on invalid socket succeeded")
	}
	if conn.LocalAddr() != nil {
		t.Fatal("LocalAddr on invalid socket is not nil")
	}
	if conn.RemoteAddr() != nil {
		t.Fatal("RemoteAddr on invalid socket is not nil")
	}
}

func TestSCTPAddrWithoutIPUsesWildcard(t *testing.T) {
	addr := (&SCTPAddr{Port: 3868}).rawBytes()
	if len(addr) != 16 {
		t.Fatalf("raw address length = %d, want IPv4 sockaddr length 16", len(addr))
	}
	if got := addr[0]; got != byte(syscall.AF_INET) {
		t.Fatalf("raw address family byte = %d, want %d", got, syscall.AF_INET)
	}
}

func TestBusyImplementsTimeoutErrors(t *testing.T) {
	err := error(busy{})
	if err.Error() != syscall.EAGAIN.Error() {
		t.Fatalf("busy error = %q, want %q", err.Error(), syscall.EAGAIN.Error())
	}
	var timeout interface{ Timeout() bool }
	if !errors.As(err, &timeout) || !timeout.Timeout() {
		t.Fatal("busy error does not report timeout")
	}
	var temporary interface{ Temporary() bool }
	if !errors.As(err, &temporary) || !temporary.Temporary() {
		t.Fatal("busy error does not report temporary status")
	}
}
