package connector

import (
	"fmt"
	"net"
	"strconv"
	"testing"
	"time"

	"github.com/fkgi/diameter"
)

func TestListenAndDialTCP(t *testing.T) {
	oldHost, oldRealm := diameter.Host, diameter.Realm
	t.Cleanup(func() {
		diameter.Host, diameter.Realm = oldHost, oldRealm
	})

	listener, err := Listen("local.example/127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()

	accepted := make(chan net.Conn, 1)
	acceptErr := make(chan error, 1)
	go func() {
		conn, err := listener.Accept()
		if err != nil {
			acceptErr <- err
			return
		}
		accepted <- conn
	}()

	port := listener.Addr().(*net.TCPAddr).Port
	conn, host, realm, err := Dial(
		"local.example/127.0.0.1:0",
		fmt.Sprintf("peer.example/127.0.0.1:%s", strconv.Itoa(port)))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if host != "127.0.0.1" || realm != "peer.example" {
		t.Fatalf("Dial peer identity = %q/%q, want 127.0.0.1/peer.example", host, realm)
	}

	select {
	case peer := <-accepted:
		defer peer.Close()
	case err := <-acceptErr:
		t.Fatal(err)
	case <-time.After(time.Second):
		t.Fatal("listener did not accept the dialed connection")
	}
}

func TestAcceptTCPValidatesPeerAddress(t *testing.T) {
	oldHost, oldRealm := diameter.Host, diameter.Realm
	t.Cleanup(func() {
		diameter.Host, diameter.Realm = oldHost, oldRealm
	})

	probe, err := net.ListenTCP("tcp", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 0})
	if err != nil {
		t.Fatal(err)
	}
	port := probe.Addr().(*net.TCPAddr).Port
	if err := probe.Close(); err != nil {
		t.Fatal(err)
	}

	type acceptResult struct {
		conn  net.Conn
		host  diameter.Identity
		realm diameter.Identity
		err   error
	}
	result := make(chan acceptResult, 1)
	go func() {
		conn, host, realm, err := Accept(
			fmt.Sprintf("local.example/127.0.0.1:%d", port),
			"peer.example/127.0.0.1:0")
		result <- acceptResult{conn: conn, host: host, realm: realm, err: err}
	}()

	var client net.Conn
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		client, err = net.DialTimeout("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)), 25*time.Millisecond)
		if err == nil {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if err != nil {
		t.Fatalf("could not connect to Accept listener: %v", err)
	}
	defer client.Close()

	select {
	case got := <-result:
		if got.err != nil {
			t.Fatal(got.err)
		}
		defer got.conn.Close()
		if got.host != "127.0.0.1" || got.realm != "peer.example" {
			t.Fatalf("Accept peer identity = %q/%q", got.host, got.realm)
		}
	case <-time.After(time.Second):
		t.Fatal("Accept did not return")
	}
}

func TestConnectorRejectsInvalidIdentities(t *testing.T) {
	if _, err := Listen("invalid"); err == nil {
		t.Fatal("Listen accepted an invalid local identity")
	}
	if _, _, _, err := Dial("invalid", "peer.example/127.0.0.1:3868"); err == nil {
		t.Fatal("Dial accepted an invalid local identity")
	}
	if _, _, _, err := Dial("local.example/127.0.0.1:0", "invalid"); err == nil {
		t.Fatal("Dial accepted an invalid peer identity")
	}
	if _, _, _, err := Accept("local.example/127.0.0.1:0", "invalid"); err == nil {
		t.Fatal("Accept accepted an invalid peer identity")
	}
}
