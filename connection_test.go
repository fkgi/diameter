package diameter

import (
	"bufio"
	"errors"
	"net"
	"testing"
	"time"
)

func TestConnectionInitiatorHandshakeRequestAndClose(t *testing.T) {
	oldHost, oldRealm := Host, Realm
	oldTransactionWait, oldWatchdogInterval := TransactionWait, WDInterval
	Host, Realm = "client.example", "example"
	TransactionWait = 2 * time.Second
	WDInterval = time.Minute
	t.Cleanup(func() {
		Host, Realm = oldHost, oldRealm
		TransactionWait, WDInterval = oldTransactionWait, oldWatchdogInterval
	})

	client, peer := net.Pipe()
	deadline := time.Now().Add(5 * time.Second)
	if err := client.SetDeadline(deadline); err != nil {
		t.Fatal(err)
	}
	if err := peer.SetDeadline(deadline); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		client.Close()
		peer.Close()
	})

	conn := &Connection{Host: "server.example", Realm: "example"}
	serveDone := make(chan error, 1)
	go func() { serveDone <- conn.DialAndServe(client) }()

	cerRead := make(chan struct{})
	peerDone := make(chan error, 1)
	go func() {
		r := bufio.NewReader(peer)
		var cer Message
		if err := cer.UnmarshalFrom(r); err != nil {
			peerDone <- err
			return
		}
		if cer.Code != 257 || !cer.FlgR {
			peerDone <- errors.New("initiator did not send CER")
			return
		}
		close(cerRead)

		cea := Message{
			Code: 257, HbHID: cer.HbHID, EtEID: cer.EtEID,
		}
		cea.SetAVP([]AVP{
			SetResultCode(Success),
			SetOriginHost("server.example"),
			SetOriginRealm("example"),
			setHostIPAddress(net.ParseIP("127.0.0.1")),
			SetVendorID(VendorID),
			setProductName(ProductName),
			SetAuthAppID(0xffffffff),
		})
		if err := cea.MarshalTo(peer); err != nil {
			peerDone <- err
			return
		}

		var req Message
		if err := req.UnmarshalFrom(r); err != nil {
			peerDone <- err
			return
		}
		if !req.FlgR || req.Code != 316 {
			peerDone <- errors.New("initiator did not send the expected request")
			return
		}
		ans := Message{
			Code: req.Code, AppID: req.AppID, HbHID: req.HbHID, EtEID: req.EtEID,
		}
		ans.SetAVP([]AVP{SetResultCode(Success)})
		if err := ans.MarshalTo(peer); err != nil {
			peerDone <- err
			return
		}

		var dpr Message
		if err := dpr.UnmarshalFrom(r); err != nil {
			peerDone <- err
			return
		}
		if dpr.Code != 282 || !dpr.FlgR {
			peerDone <- errors.New("initiator did not send DPR during close")
			return
		}
		dpa := Message{
			Code: 282, HbHID: dpr.HbHID, EtEID: dpr.EtEID,
		}
		dpa.SetAVP([]AVP{
			SetResultCode(Success),
			SetOriginHost("server.example"),
			SetOriginRealm("example"),
		})
		peerDone <- dpa.MarshalTo(peer)
	}()

	select {
	case <-cerRead:
	case err := <-peerDone:
		t.Fatalf("peer could not read CER: %v", err)
	case <-time.After(2 * time.Second):
		t.Fatal("initiator did not send CER")
	}

	openDeadline := time.Now().Add(2 * time.Second)
	for conn.State() != "open" && time.Now().Before(openDeadline) {
		time.Sleep(time.Millisecond)
	}
	if got := conn.State(); got != "open" {
		t.Fatalf("connection state after CEA = %q, want open", got)
	}

	answer := conn.send(Message{
		FlgR: true, Code: 316, AppID: 0, HbHID: 0x1234, EtEID: 0x5678,
	})
	if answer.FlgR || answer.Code != 316 || answer.HbHID != 0x1234 || answer.EtEID != 0x5678 {
		t.Fatalf("unexpected request answer: %#v", answer)
	}
	barrier := make(chan struct{})
	conn.notify <- connectionTestBarrier{reached: barrier}
	select {
	case <-barrier:
	case <-time.After(time.Second):
		t.Fatal("response event did not finish before shutdown")
	}

	closeDone := make(chan struct{})
	go func() {
		conn.Close(Rebooting)
		close(closeDone)
	}()
	select {
	case <-closeDone:
	case <-time.After(2 * time.Second):
		t.Fatal("Close did not enqueue the graceful shutdown")
	}

	select {
	case err := <-peerDone:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("peer did not complete the DPR/DPA exchange")
	}
	select {
	case err := <-serveDone:
		if err != nil {
			t.Fatalf("DialAndServe() = %v, want nil", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("connection state machine did not stop")
	}
}

type connectionTestBarrier struct {
	reached chan struct{}
}

func (connectionTestBarrier) String() string {
	return "test barrier"
}

func (e connectionTestBarrier) exec(*Connection) error {
	close(e.reached)
	return nil
}

func TestConnectEventSendsCER(t *testing.T) {
	oldHost, oldRealm := Host, Realm
	Host, Realm = "client.example", "example"
	t.Cleanup(func() {
		Host, Realm = oldHost, oldRealm
	})

	local, peer := net.Pipe()
	defer local.Close()
	defer peer.Close()

	c := &Connection{
		conn:     local,
		notify:   make(chan stateEvent, 1),
		sndQueue: make(map[uint32]chan Message),
	}
	readDone := make(chan Message, 1)
	readErr := make(chan error, 1)
	go func() {
		var m Message
		if err := m.UnmarshalFrom(bufio.NewReader(peer)); err != nil {
			readErr <- err
			return
		}
		readDone <- m
	}()

	if err := (eventConnect{}).exec(c); err != nil {
		t.Fatal(err)
	}
	if got := c.State(); got != "waitCEA" {
		t.Fatalf("state after Connect = %q, want waitCEA", got)
	}
	if c.wdTimer == nil {
		t.Fatal("Connect did not start a CEA timeout")
	}
	c.wdTimer.Stop()

	select {
	case m := <-readDone:
		if m.Code != 257 || !m.FlgR {
			t.Fatalf("Connect sent message %#v, want CER request", m)
		}
		avps, err := m.GetAVP()
		if err != nil {
			t.Fatal(err)
		}
		if len(avps) == 0 {
			t.Fatal("CER has no AVPs")
		}
	case err := <-readErr:
		t.Fatal(err)
	case <-time.After(time.Second):
		t.Fatal("Connect did not send CER")
	}
}

func TestResponderCERValidationAndSuccess(t *testing.T) {
	oldHost, oldRealm := Host, Realm
	Host, Realm = "local.example", "example"
	t.Cleanup(func() {
		Host, Realm = oldHost, oldRealm
	})

	tests := []struct {
		name       string
		message    Message
		wantState  string
		wantResult uint32
		wantErr    bool
	}{
		{
			name:      "valid CER",
			message:   Message{FlgR: true, Code: 257, HbHID: 1, EtEID: 2},
			wantState: "open", wantResult: Success,
		},
		{
			name:      "missing application",
			message:   Message{FlgR: true, Code: 257, HbHID: 3, EtEID: 4},
			wantState: "waitCER", wantResult: MissingAvp, wantErr: true,
		},
	}
	for i := range tests {
		tests[i].message.SetAVP([]AVP{
			SetOriginHost("peer.example"),
			SetOriginRealm("example"),
			setHostIPAddress(net.ParseIP("192.0.2.1")),
		})
		if tests[i].name == "valid CER" {
			tests[i].message.SetAVP(append(mustAVPs(t, tests[i].message), SetAuthAppID(0xffffffff)))
		}
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			local, peer := net.Pipe()
			defer local.Close()
			defer peer.Close()

			c := &Connection{
				conn: local, notify: make(chan stateEvent, 2),
				commonApp: make(map[uint32]application),
			}
			c.update(waitCER)
			responseCh := make(chan Message, 1)
			errCh := make(chan error, 1)
			go func() {
				var response Message
				if err := response.UnmarshalFrom(bufio.NewReader(peer)); err != nil {
					errCh <- err
					return
				}
				responseCh <- response
			}()

			err := (eventRcvCER{m: tt.message}).exec(c)
			if (err != nil) != tt.wantErr {
				t.Fatalf("CER handler error = %v, wantErr %t", err, tt.wantErr)
			}
			if got := c.State(); got != tt.wantState {
				t.Fatalf("state after CER = %q, want %q", got, tt.wantState)
			}
			if c.wdTimer != nil {
				c.wdTimer.Stop()
			}

			select {
			case response := <-responseCh:
				if response.Code != 257 || response.FlgR {
					t.Fatalf("CER response = %#v", response)
				}
				avps, err := response.GetAVP()
				if err != nil {
					t.Fatal(err)
				}
				var gotResult uint32
				for _, avp := range avps {
					if avp.Code == 268 || avp.Code == 297 {
						gotResult, err = GetResultCode(avp)
						if err != nil {
							t.Fatal(err)
						}
						break
					}
				}
				if gotResult != tt.wantResult {
					t.Fatalf("CEA result = %d, want %d", gotResult, tt.wantResult)
				}
			case err := <-errCh:
				t.Fatal(err)
			case <-time.After(time.Second):
				t.Fatal("CER handler did not send CEA")
			}
		})
	}
}

func mustAVPs(t *testing.T, m Message) []AVP {
	t.Helper()
	avps, err := m.GetAVP()
	if err != nil {
		t.Fatal(err)
	}
	return avps
}

func TestWatchdogEvents(t *testing.T) {
	oldHost, oldRealm := Host, Realm
	oldMax := WDMaxSend
	Host, Realm = "local.example", "example"
	WDMaxSend = 1
	t.Cleanup(func() {
		Host, Realm = oldHost, oldRealm
		WDMaxSend = oldMax
	})

	local, peer := net.Pipe()
	defer local.Close()
	defer peer.Close()

	c := &Connection{
		conn: local, Host: "peer.example", Realm: "example",
		notify: make(chan stateEvent, 4), sndQueue: make(map[uint32]chan Message),
	}
	c.update(open)
	c.wdTimer = time.NewTimer(time.Hour)
	defer c.wdTimer.Stop()

	startMessageReader := func() (<-chan Message, <-chan error) {
		result := make(chan Message, 1)
		errs := make(chan error, 1)
		go func() {
			var m Message
			if err := m.UnmarshalFrom(bufio.NewReader(peer)); err != nil {
				errs <- err
				return
			}
			result <- m
		}()
		return result, errs
	}
	awaitMessage := func(result <-chan Message, errs <-chan error) Message {
		t.Helper()
		select {
		case m := <-result:
			return m
		case err := <-errs:
			t.Fatal(err)
		case <-time.After(time.Second):
			t.Fatal("timed out waiting for watchdog message")
		}
		return Message{}
	}

	result, errs := startMessageReader()
	if err := (eventWatchdog{}).exec(c); err != nil {
		t.Fatal(err)
	}
	dwr := awaitMessage(result, errs)
	if dwr.Code != 280 || !dwr.FlgR || c.wdCount != 1 {
		t.Fatalf("first watchdog = %#v, count %d", dwr, c.wdCount)
	}

	if err := (eventRcvDWA{m: Message{
		Code: 280, HbHID: dwr.HbHID, EtEID: dwr.EtEID,
		AVPs: mustMarshalAVPs(t, []AVP{
			SetResultCode(Success), SetOriginHost("peer.example"), SetOriginRealm("example"),
		}),
	}}).exec(c); err != nil {
		t.Fatal(err)
	}
	if _, ok := c.sndQueue[dwr.HbHID]; ok {
		t.Fatal("DWA did not remove the correlated watchdog request")
	}

	result, errs = startMessageReader()
	if err := (eventWatchdog{}).exec(c); err != nil {
		t.Fatal(err)
	}
	_ = awaitMessage(result, errs)
	if err := (eventWatchdog{}).exec(c); err == nil {
		t.Fatal("expired watchdog was accepted")
	}
	select {
	case event := <-c.notify:
		if _, ok := event.(eventPeerDisc); !ok {
			t.Fatalf("watchdog timeout queued %T, want eventPeerDisc", event)
		}
	default:
		t.Fatal("watchdog timeout did not queue peer disconnect")
	}
}

func mustMarshalAVPs(t *testing.T, avps []AVP) []byte {
	t.Helper()
	var message Message
	message.SetAVP(avps)
	return message.AVPs
}

func TestDisconnectPeerRequestAndAnswer(t *testing.T) {
	oldHost, oldRealm := Host, Realm
	Host, Realm = "local.example", "example"
	t.Cleanup(func() {
		Host, Realm = oldHost, oldRealm
	})

	local, peer := net.Pipe()
	defer local.Close()
	defer peer.Close()

	c := &Connection{
		conn: local, Host: "peer.example", Realm: "example",
		notify: make(chan stateEvent, 2), sndQueue: make(map[uint32]chan Message),
	}
	c.update(open)
	c.wdTimer = time.NewTimer(time.Hour)
	defer c.wdTimer.Stop()

	responseCh := make(chan Message, 1)
	go func() {
		var response Message
		if err := response.UnmarshalFrom(bufio.NewReader(peer)); err != nil {
			return
		}
		responseCh <- response
	}()

	request := Message{
		FlgR: true, Code: 282, HbHID: 41, EtEID: 42,
		AVPs: mustMarshalAVPs(t, []AVP{
			SetOriginHost("peer.example"), SetOriginRealm("example"), setDisconnectCause(Rebooting),
		}),
	}
	if err := (eventRcvDPR{m: request}).exec(c); err != nil {
		t.Fatal(err)
	}
	if got := c.State(); got != "closing" {
		t.Fatalf("state after DPR = %q, want closing", got)
	}
	if response := receiveMessage(t, responseCh); response.Code != 282 || response.FlgR {
		t.Fatalf("DPR response = %#v", response)
	}

	c.sndQueue[51] = make(chan Message)
	answer := Message{
		Code: 282, HbHID: 51, EtEID: 52,
		AVPs: mustMarshalAVPs(t, []AVP{
			SetResultCode(Success), SetOriginHost("peer.example"), SetOriginRealm("example"),
		}),
	}
	if err := (eventRcvDPA{m: answer}).exec(c); err != nil {
		t.Fatal(err)
	}
	if _, ok := c.sndQueue[51]; ok {
		t.Fatal("DPA did not remove the correlated request")
	}
	select {
	case event := <-c.notify:
		if _, ok := event.(eventPeerDisc); !ok {
			t.Fatalf("DPA queued %T, want eventPeerDisc", event)
		}
	default:
		t.Fatal("DPA did not queue peer disconnect")
	}
}

func receiveMessage(t *testing.T, ch <-chan Message) Message {
	t.Helper()
	select {
	case m := <-ch:
		return m
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for Diameter message")
		return Message{}
	}
}
