package main

import (
	"bytes"
	"errors"
	"fmt"
	"net"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/fkgi/diameter"
	"github.com/fkgi/diameter/dictionary"
)

func resetMetrics() {
	tx := <-txMetrics
	for k := range tx {
		delete(tx, k)
	}
	txMetrics <- tx

	rx := <-rxMetrics
	for k := range rx {
		delete(rx, k)
	}
	rxMetrics <- rx
}

func snapshotMetrics(ch chan map[string]uint64) map[string]uint64 {
	m := <-ch
	out := make(map[string]uint64, len(m))
	for k, v := range m {
		out[k] = v
	}
	ch <- m
	return out
}

func TestCountRequestAndDiscard(t *testing.T) {
	resetMetrics()
	t.Cleanup(resetMetrics)

	msg := diameter.Message{FlgR: true}
	count(msg, true, nil)
	count(msg, true, diameter.RejectRxMessage{State: "open"})
	count(msg, false, nil)

	rx := snapshotMetrics(rxMetrics)
	tx := snapshotMetrics(txMetrics)
	if rx["request"] != 2 {
		t.Fatalf("rx request count = %d, want 2", rx["request"])
	}
	if tx["discard"] != 1 {
		t.Fatalf("discard count = %d, want 1", tx["discard"])
	}
	if tx["request"] != 1 {
		t.Fatalf("tx request count = %d, want 1", tx["request"])
	}
}

func TestCountAnswerResultClasses(t *testing.T) {
	resetMetrics()
	t.Cleanup(resetMetrics)

	rxAnswer := diameter.Message{FlgR: false}
	rxAnswer.SetAVP([]diameter.AVP{diameter.SetResultCode(2001)})
	count(rxAnswer, true, nil)

	txAnswer := diameter.Message{FlgR: false}
	txAnswer.SetAVP([]diameter.AVP{diameter.SetResultCode(3001)})
	count(txAnswer, false, nil)

	rx := snapshotMetrics(rxMetrics)
	tx := snapshotMetrics(txMetrics)
	if rx["2000"] != 1 {
		t.Fatalf("rx 2000 result count = %d, want 1", rx["2000"])
	}
	if tx["3000"] != 1 {
		t.Fatalf("tx 3000 result count = %d, want 1", tx["3000"])
	}
}

func TestCountInvalidIncomingAnswer(t *testing.T) {
	resetMetrics()
	t.Cleanup(resetMetrics)

	count(diameter.Message{FlgR: false}, true, errors.New("bad answer"))

	tx := snapshotMetrics(txMetrics)
	if tx["invalid"] != 1 {
		t.Fatalf("invalid answer count = %d, want 1", tx["invalid"])
	}
}

func TestMetricsHandlerIncludesCounters(t *testing.T) {
	resetMetrics()
	t.Cleanup(resetMetrics)

	tx := <-txMetrics
	tx["request"] = 3
	txMetrics <- tx
	rx := <-rxMetrics
	rx["2000"] = 2
	rxMetrics <- rx

	rec := httptest.NewRecorder()
	metricsHandler(rec, httptest.NewRequest("GET", "/metrics", bytes.NewReader(nil)))

	body := rec.Body.String()
	if rec.Code != 200 {
		t.Fatalf("metrics status = %d, want 200", rec.Code)
	}
	for _, line := range []string{
		`roundrobin_tx_diam_message{type="request"} 3`,
		`roundrobin_rx_diam_message{type="2000"} 2`,
	} {
		if !strings.Contains(body, line) {
			t.Fatalf("metrics output missing %q:\n%s", line, body)
		}
	}
}

func TestSelectConWithoutConnections(t *testing.T) {
	list := <-connections
	old := make(map[net.Conn]*diameter.Connection, len(list))
	for k, v := range list {
		old[k] = v
	}
	clear(list)
	connections <- list
	t.Cleanup(func() {
		list = <-connections
		clear(list)
		for k, v := range old {
			list[k] = v
		}
		connections <- list
	})

	if got := selectCon(diameter.Message{}); got != nil {
		t.Fatalf("selectCon() = %v, want nil", got)
	}
}

func TestSelectConSkipsClosedConnections(t *testing.T) {
	local, peer := net.Pipe()
	defer local.Close()
	defer peer.Close()

	list := <-connections
	old := make(map[net.Conn]*diameter.Connection, len(list))
	for key, value := range list {
		old[key] = value
		delete(list, key)
	}
	list[local] = &diameter.Connection{}
	connections <- list
	t.Cleanup(func() {
		list = <-connections
		clear(list)
		for key, value := range old {
			list[key] = value
		}
		connections <- list
	})

	if got := selectCon(diameter.Message{}); got != nil {
		t.Fatalf("selectCon() = %p, want nil for a closed connection", got)
	}
}

func TestEncodeAVPs(t *testing.T) {
	if err := dictionary.LoadDictionary(); err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		name  string
		input string
		count int
		fail  bool
	}{
		{name: "empty", input: " \n\t", count: 0},
		{name: "valid", input: `{"Session-Id":"session","User-Name":"user"}`, count: 2},
		{name: "invalid JSON", input: `{`, fail: true},
		{name: "unknown AVP", input: `{"not-an-AVP":"value"}`, fail: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			avps, err := encodeAVPs(tt.input)
			if (err != nil) != tt.fail {
				t.Fatalf("encodeAVPs() error = %v, want fail=%t", err, tt.fail)
			}
			if !tt.fail && len(avps) != tt.count {
				t.Fatalf("encodeAVPs() returned %d AVPs, want %d", len(avps), tt.count)
			}
		})
	}
}

func TestAppendConRegistersAndRemovesConnection(t *testing.T) {
	local, peer := net.Pipe()
	defer local.Close()
	defer peer.Close()

	list := <-connections
	if len(list) != 0 {
		connections <- list
		t.Fatalf("test requires empty connection list, got %d", len(list))
	}
	connections <- list

	wantErr := fmt.Errorf("test connection ended")
	called := false
	appendCon(local, &diameter.Connection{Host: "peer.example", Realm: "example"},
		func(got net.Conn) error {
			called = true
			if got != local {
				t.Errorf("callback connection = %v, want %v", got, local)
			}
			current := <-connections
			registered := current[local]
			connections <- current
			if registered == nil || registered.Host != "peer.example" {
				t.Errorf("connection was not registered before callback: %v", registered)
			}
			return wantErr
		})
	if !called {
		t.Fatal("appendCon did not call the connection handler")
	}

	list = <-connections
	defer func() { connections <- list }()
	if _, ok := list[local]; ok {
		t.Fatal("appendCon left a completed connection registered")
	}
}

func TestDialStopsAfterShutdownSignal(t *testing.T) {
	oldBlock := block
	block = make(chan any)
	close(block)
	t.Cleanup(func() { block = oldBlock })

	calls := 0
	dial(func() (net.Conn, error) {
		calls++
		return nil, fmt.Errorf("expected test dial failure")
	}, &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 3868}, "peer.example", "example")
	if calls != 1 {
		t.Fatalf("dial attempted %d connections after shutdown signal, want 1", calls)
	}
}

func TestTraceHelpers(t *testing.T) {
	traceMessage("peer.example", "Rx", diameter.Message{Code: 999}, errors.New("bad message"))
	traceHTTPHandling("Tx", "/test", []byte(`{}`), 503, nil, errors.New("backend unavailable"))
	traceOpenConnection(&diameter.Connection{Host: "peer.example", Realm: "example"}, "closed", "open")
	traceOpenConnection(&diameter.Connection{}, "open", "closed")
}
