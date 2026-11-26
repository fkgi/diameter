package diameter

import (
	"bufio"
	"errors"
	"net"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestBaseAVPHelpersRoundTrip(t *testing.T) {
	tests := []struct {
		name string
		avp  AVP
		read func(AVP) error
	}{
		{
			name: "host-ip-address",
			avp:  setHostIPAddress(net.ParseIP("192.0.2.1")),
			read: func(a AVP) error { _, err := getHostIPAddress(a); return err },
		},
		{
			name: "firmware-revision",
			avp:  setFirmwareRevision(42),
			read: func(a AVP) error { _, err := getFirmwareRevision(a); return err },
		},
		{
			name: "product-name",
			avp:  setProductName("test"),
			read: func(a AVP) error { _, err := getProductName(a); return err },
		},
		{
			name: "disconnect-cause",
			avp:  setDisconnectCause(Busy),
			read: func(a AVP) error { _, err := getDisconnectCause(a); return err },
		},
		{
			name: "origin-state-id",
			avp:  setOriginStateID(42),
			read: func(a AVP) error { _, err := getOriginStateID(a); return err },
		},
		{
			name: "failed-avp",
			avp:  setFailedAVP([]AVP{SetSessionID("session")}),
			read: func(a AVP) error { _, err := getFailedAVP(a); return err },
		},
		{
			name: "supported-vendor-id",
			avp:  setSupportedVendorID(42),
			read: func(a AVP) error { _, err := getSupportedVendorID(a); return err },
		},
		{
			name: "inband-security-id",
			avp:  AVP{Code: 299, Mandatory: true, Data: []byte{0, 0, 0, 1}},
			read: func(a AVP) error { _, err := getInbandSecurityID(a); return err },
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := tt.read(tt.avp); err != nil {
				t.Fatal(err)
			}
		})
	}

	if _, err := getDisconnectCause(AVP{Code: 273, Mandatory: true, Data: []byte{0, 0, 0, 3}}); err == nil {
		t.Fatal("getDisconnectCause accepted an unsupported cause")
	}
	if _, err := getFirmwareRevision(AVP{Code: 267, Mandatory: true, Data: []byte{0, 0, 0, 1}}); err == nil {
		t.Fatal("getFirmwareRevision accepted an invalid Mandatory bit")
	}
}

func TestGenericAVPAndNextSession(t *testing.T) {
	a := SetGenericAVP(10, 20, "data")
	if a.Code != 10 || a.VendorID != 20 || string(a.Data) != "data" {
		t.Fatalf("SetGenericAVP() = %#v", a)
	}
	if !strings.Contains(a.String(), "AVP Code      =10") {
		t.Fatalf("AVP.String() omitted its code: %q", a.String())
	}

	session := NextSession("host.example")
	parts := strings.Split(session, ";")
	if len(parts) != 4 || parts[0] != "host.example" || parts[3] != "0" {
		t.Fatalf("NextSession() = %q, want host.example;<timestamp>;<id>;0", session)
	}
	if _, err := strconv.ParseInt(parts[1], 10, 64); err != nil {
		t.Fatalf("NextSession() timestamp %q is not an integer", parts[1])
	}
	if _, err := strconv.ParseUint(parts[2], 10, 32); err != nil {
		t.Fatalf("NextSession() sequence %q is not an integer", parts[2])
	}
}

func TestConnectionAccessors(t *testing.T) {
	left, right := net.Pipe()
	defer left.Close()
	defer right.Close()

	c := &Connection{
		conn:     left,
		notify:   make(chan stateEvent, 3),
		rcvQueue: make(chan Message, 4),
		sndQueue: map[uint32]chan Message{1: make(chan Message)},
		commonApp: map[uint32]application{
			4: {handlers: map[uint32]Handler{}},
		},
	}
	if c.LocalAddr() == nil || c.PeerAddr() == nil {
		t.Fatal("connection address accessor returned nil")
	}
	if c.RxQueue() != 0 || c.TxQueue() != 1 || c.EventQueue() != 0 {
		t.Fatal("connection queue accessors returned unexpected lengths")
	}
	if got := c.AvailableApplications(); len(got) != 0 {
		t.Fatalf("AvailableApplications() in closed state = %v, want empty", got)
	}
	c.update(open)
	if got := c.AvailableApplications(); len(got) != 1 || got[0] != 4 {
		t.Fatalf("AvailableApplications() = %v, want [4]", got)
	}
	if SharedMessagegQueue() < 0 || ActiveSharedWorkers() < minWorkers {
		t.Fatal("shared worker accessors returned an invalid count")
	}
}

func TestClosedStateRejectsProtocolEvents(t *testing.T) {
	c := &Connection{notify: make(chan stateEvent, 1)}
	tests := []struct {
		name string
		run  func() error
	}{
		{"watchdog", func() error { return (eventWatchdog{}).exec(c) }},
		{"lock", func() error { return (eventLock{}).exec(c) }},
		{"stop", func() error { return (eventStop{cause: Rebooting}).exec(c) }},
		{"request", func() error { return (eventRcvReq{}).exec(c) }},
		{"answer", func() error { return (eventRcvAns{}).exec(c) }},
		{"CER", func() error { return (eventRcvCER{}).exec(c) }},
		{"CEA", func() error { return (eventRcvCEA{}).exec(c) }},
		{"DWR", func() error { return (eventRcvDWR{}).exec(c) }},
		{"DWA", func() error { return (eventRcvDWA{}).exec(c) }},
		{"DPR", func() error { return (eventRcvDPR{}).exec(c) }},
		{"DPA", func() error { return (eventRcvDPA{}).exec(c) }},
		{"send", func() error { return (eventSndMsg{}).exec(c) }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := tt.run(); err == nil {
				t.Fatal("event was accepted while connection is closed")
			}
		})
	}

	wantReason := errors.New("already closed")
	if err := (eventPeerDisc{reason: wantReason}).exec(c); !errors.Is(err, wantReason) {
		t.Fatalf("eventPeerDisc on closed connection returned %v, want %v", err, wantReason)
	}
}

func TestStateNamesAndEventNames(t *testing.T) {
	for state, want := range map[conState]string{
		closed: "closed", waitCER: "waitCER", waitCEA: "waitCEA",
		open: "open", locked: "locked", closing: "closing", shutdown: "shutdown",
	} {
		if got := state.String(); got != want {
			t.Errorf("state %d String() = %q, want %q", state, got, want)
		}
	}

	for _, event := range []interface{ String() string }{
		eventInit{}, eventConnect{}, eventWatchdog{}, eventLock{}, eventStop{},
		eventPeerDisc{}, eventSndMsg{}, eventRcvReq{}, eventRcvAns{},
		eventRcvCER{}, eventRcvCEA{}, eventRcvDWR{}, eventRcvDWA{},
		eventRcvDPR{}, eventRcvDPA{},
	} {
		if got := event.String(); got == "" {
			t.Errorf("%T.String() returned an empty string", event)
		}
	}
}

func TestDefaultTxHandlerOnClosedConnection(t *testing.T) {
	oldHost, oldRealm := Host, Realm
	Host, Realm = "local.example", "example"
	defer func() { Host, Realm = oldHost, oldRealm }()

	m := Message{FlgR: true, Code: 272, AppID: 4, HbHID: 1, EtEID: 2}
	answer := (&Connection{}).DefaultTxHandler(m)
	if answer.FlgR || !answer.FlgE {
		t.Fatalf("DefaultTxHandler() returned unexpected flags: %#v", answer)
	}
	avps, err := answer.GetAVP()
	if err != nil {
		t.Fatal(err)
	}
	if len(avps) == 0 {
		t.Fatal("DefaultTxHandler() returned no answer AVPs")
	}
}

func TestHandleMessageDispatchAndFallback(t *testing.T) {
	const (
		appID = uint32(0xfedcba97)
		code  = uint32(0xfedcba96)
	)
	called := false
	Handle(code, appID, 0, func(retry bool, avps []AVP) (bool, []AVP) {
		called = true
		if retry || len(avps) != 1 {
			t.Errorf("handler received retry=%t and %d AVPs", retry, len(avps))
		}
		return true, []AVP{SetResultCode(UnableToComply)}
	}, nil)

	req := Message{
		FlgR: true, Code: code, AppID: appID, HbHID: 11, EtEID: 12,
		notify: make(chan stateEvent, 1),
	}
	req.SetAVP([]AVP{SetSessionID("session")})
	handleMsg(req)

	event, ok := (<-req.notify).(eventSndMsg)
	if !ok {
		t.Fatal("handleMsg did not emit an answer event")
	}
	if !called || event.m.FlgR || !event.m.FlgE ||
		event.m.Code != req.Code || event.m.AppID != req.AppID ||
		event.m.HbHID != req.HbHID || event.m.EtEID != req.EtEID {
		t.Fatalf("unexpected dispatched answer: called=%t, message=%#v", called, event.m)
	}
	avps, err := event.m.GetAVP()
	if err != nil {
		t.Fatal(err)
	}
	if len(avps) != 1 {
		t.Fatalf("answer contains %d AVPs, want 1", len(avps))
	}

	fallback := Message{
		FlgR: true, Code: code + 1, AppID: appID + 1, HbHID: 21, EtEID: 22,
		notify: make(chan stateEvent, 1),
	}
	handleMsg(fallback)
	event, ok = (<-fallback.notify).(eventSndMsg)
	if !ok {
		t.Fatal("fallback path did not emit an answer event")
	}
	if event.m.FlgR || event.m.HbHID != fallback.HbHID || event.m.EtEID != fallback.EtEID {
		t.Fatalf("unexpected fallback answer: %#v", event.m)
	}
}

func TestHandleMessageRejectsMalformedAVP(t *testing.T) {
	const (
		appID = uint32(0xfedcba95)
		code  = uint32(0xfedcba94)
	)
	called := false
	Handle(code, appID, 0, func(bool, []AVP) (bool, []AVP) {
		called = true
		return false, nil
	}, nil)
	req := Message{
		FlgR: true, Code: code, AppID: appID, HbHID: 31, EtEID: 32,
		AVPs:   []byte{0, 0, 0, 1, 0, 0, 0, 7},
		notify: make(chan stateEvent, 1),
	}
	handleMsg(req)
	event, ok := (<-req.notify).(eventSndMsg)
	if !ok {
		t.Fatal("malformed request did not produce an answer event")
	}
	if called || !event.m.FlgE {
		t.Fatalf("malformed request was dispatched: called=%t, answer=%#v", called, event.m)
	}
	avps, err := event.m.GetAVP()
	if err != nil {
		t.Fatal(err)
	}
	if len(avps) == 0 {
		t.Fatal("malformed-AVP answer has no result code")
	}
}

func TestReceiveRequestQueuesStatefulMessage(t *testing.T) {
	c := &Connection{
		notify:   make(chan stateEvent, 1),
		rcvQueue: make(chan Message, 1),
		wdCount:  1,
	}
	c.update(open)
	req := Message{
		FlgR: true, Code: 272, AppID: 4, HbHID: 51, EtEID: 52,
	}
	req.SetAVP([]AVP{SetAuthSessionState(true)})
	if err := (eventRcvReq{m: req}).exec(c); err != nil {
		t.Fatal(err)
	}
	select {
	case got := <-c.rcvQueue:
		if got.Code != req.Code || got.AppID != req.AppID || got.HbHID != req.HbHID || got.EtEID != req.EtEID {
			t.Fatalf("queued message = %#v, want %#v", got, req)
		}
		if got.notify != c.notify {
			t.Fatal("queued request is missing its connection event queue")
		}
	default:
		t.Fatal("stateful request was not queued")
	}
}

func TestReceiveRequestRejectsUnsupportedApplication(t *testing.T) {
	local, peer := net.Pipe()
	defer local.Close()
	defer peer.Close()

	c := &Connection{
		conn: local, notify: make(chan stateEvent, 1),
		commonApp: map[uint32]application{5: {}},
		wdCount:   1,
	}
	c.update(open)
	answerCh := make(chan Message, 1)
	go func() {
		var m Message
		if err := m.UnmarshalFrom(bufio.NewReader(peer)); err != nil {
			return
		}
		answerCh <- m
	}()

	err := (eventRcvReq{m: Message{
		FlgR: true, Code: 272, AppID: 4, HbHID: 61, EtEID: 62,
	}}).exec(c)
	if err == nil {
		t.Fatal("request for unsupported application was accepted")
	}
	select {
	case answer := <-answerCh:
		if answer.FlgR || !answer.FlgE || answer.HbHID != 61 {
			t.Fatalf("unsupported-application answer = %#v", answer)
		}
	case <-time.After(time.Second):
		t.Fatal("unsupported application did not receive an error answer")
	}
}

func TestMessageStringAndGetAVPHandleMalformedInput(t *testing.T) {
	m := Message{AVPs: []byte{0, 0, 0, 1, 0, 0, 0, 7}}
	if _, err := m.GetAVP(); err == nil {
		t.Fatal("GetAVP accepted malformed AVP data")
	}
	if got := m.String(); got == "" {
		t.Fatal("Message.String returned an empty string")
	}
}
