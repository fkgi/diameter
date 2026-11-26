package diameter

import (
	"bytes"
	"encoding/binary"
	"errors"
	"net"
	"strings"
	"testing"
	"time"
)

func TestParseIdentityAndURI(t *testing.T) {
	tests := []struct {
		name string
		text string
		want URI
	}{
		{
			name: "defaults",
			text: "aaa://peer.example",
			want: URI{Scheme: "aaa", Fqdn: "peer.example"},
		},
		{
			name: "all optional fields",
			text: "aaa://peer.example:3869;transport=tcp;protocol=diameter",
			want: URI{
				Scheme: "aaa", Fqdn: "peer.example", Port: 3869,
				Transport: "tcp", Protocol: "diameter",
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ParseURI(tt.text)
			if err != nil {
				t.Fatal(err)
			}
			if got != tt.want {
				t.Fatalf("ParseURI() = %#v, want %#v", got, tt.want)
			}
			if got.String() != tt.text && tt.name != "defaults" {
				t.Fatalf("String() = %q, want %q", got.String(), tt.text)
			}
		})
	}

	for _, text := range []string{"", "peer.example", "aaa://peer.example:0", "aaa://peer.example:65536"} {
		if _, err := ParseURI(text); err == nil {
			t.Errorf("ParseURI(%q) unexpectedly succeeded", text)
		}
	}

	if got, err := ParseIdentity("peer.example"); err != nil || got != "peer.example" {
		t.Fatalf("ParseIdentity() = %q, %v", got, err)
	}
	if _, err := ParseIdentity("bad..example"); err == nil {
		t.Fatal("ParseIdentity accepted an invalid identity")
	}
}

func TestAVPMarshalUnmarshal(t *testing.T) {
	tests := []struct {
		name string
		avp  AVP
	}{
		{name: "plain", avp: AVP{Code: 1, Mandatory: true, Data: []byte("abc")}},
		{name: "vendor", avp: AVP{Code: 2, VendorID: 41102, Protected: true, Data: []byte{1, 2, 3, 4}}},
		{name: "empty", avp: AVP{Code: 3, Data: []byte{}}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var wire bytes.Buffer
			if err := tt.avp.MarshalTo(&wire); err != nil {
				t.Fatal(err)
			}

			var got AVP
			if err := got.UnmarshalFrom(&wire); err != nil {
				t.Fatal(err)
			}
			if got.Code != tt.avp.Code || got.VendorID != tt.avp.VendorID ||
				got.Mandatory != tt.avp.Mandatory || got.Protected != tt.avp.Protected ||
				!bytes.Equal(got.Data, tt.avp.Data) {
				t.Fatalf("round trip = %#v, want %#v", got, tt.avp)
			}
		})
	}
}

func TestAVPRejectsInvalidLengths(t *testing.T) {
	for _, wire := range [][]byte{
		{0, 0, 0, 1, 0, 0, 0, 7},
		{0, 0, 0, 1, 0, 0, 0, 12, 1, 2},
		{0, 0, 0, 1, 0x80, 0, 0, 8, 1, 2, 3, 4},
	} {
		var avp AVP
		if err := avp.UnmarshalFrom(bytes.NewReader(wire)); err == nil {
			t.Errorf("UnmarshalFrom(% x) unexpectedly succeeded", wire)
		}
	}
}

func TestAVPMarshalRejectsWireLengthOverflow(t *testing.T) {
	avp := AVP{Code: 1, Data: make([]byte, 0xffffff)}
	if err := avp.MarshalTo(&bytes.Buffer{}); err == nil {
		t.Fatal("MarshalTo unexpectedly accepted an AVP larger than the wire limit")
	}
}

func TestAVPEncodeDecodeValues(t *testing.T) {
	ip := net.ParseIP("2001:db8::1")
	tests := []struct {
		name string
		in   any
		out  any
	}{
		{name: "string", in: "value", out: new(string)},
		{name: "bytes", in: []byte{1, 2, 3}, out: new([]byte)},
		{name: "identity", in: Identity("peer.example"), out: new(Identity)},
		{name: "uri", in: URI{Scheme: "aaa", Fqdn: "peer.example"}, out: new(URI)},
		{name: "int32", in: int32(-10), out: new(int32)},
		{name: "uint32", in: uint32(10), out: new(uint32)},
		{name: "int64", in: int64(-10), out: new(int64)},
		{name: "uint64", in: uint64(10), out: new(uint64)},
		{name: "float32", in: float32(1.25), out: new(float32)},
		{name: "float64", in: float64(1.25), out: new(float64)},
		{name: "address", in: ip, out: new(net.IP)},
		{name: "enumerated", in: Enumerated(2), out: new(Enumerated)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var avp AVP
			if err := avp.Encode(tt.in); err != nil {
				t.Fatal(err)
			}
			if err := avp.Decode(tt.out); err != nil {
				t.Fatal(err)
			}
			switch got := tt.out.(type) {
			case *string:
				if *got != tt.in {
					t.Fatalf("got %q, want %q", *got, tt.in)
				}
			case *[]byte:
				if !bytes.Equal(*got, tt.in.([]byte)) {
					t.Fatalf("got %v, want %v", *got, tt.in)
				}
			case *Identity:
				if *got != tt.in {
					t.Fatalf("got %q, want %q", *got, tt.in)
				}
			case *URI:
				if *got != tt.in {
					t.Fatalf("got %#v, want %#v", *got, tt.in)
				}
			case *int32:
				if *got != tt.in {
					t.Fatalf("got %v, want %v", *got, tt.in)
				}
			case *uint32:
				if *got != tt.in {
					t.Fatalf("got %v, want %v", *got, tt.in)
				}
			case *int64:
				if *got != tt.in {
					t.Fatalf("got %v, want %v", *got, tt.in)
				}
			case *uint64:
				if *got != tt.in {
					t.Fatalf("got %v, want %v", *got, tt.in)
				}
			case *float32:
				if *got != tt.in {
					t.Fatalf("got %v, want %v", *got, tt.in)
				}
			case *float64:
				if *got != tt.in {
					t.Fatalf("got %v, want %v", *got, tt.in)
				}
			case *net.IP:
				if !got.Equal(tt.in.(net.IP)) {
					t.Fatalf("got %v, want %v", *got, tt.in)
				}
			case *Enumerated:
				if *got != tt.in {
					t.Fatalf("got %v, want %v", *got, tt.in)
				}
			default:
				t.Fatalf("unhandled output type %T", tt.out)
			}
		})
	}
}

func TestTimeAVPEncoding(t *testing.T) {
	when := time.Date(2024, time.January, 2, 3, 4, 5, 0, time.UTC)
	var avp AVP
	if err := avp.Encode(when); err != nil {
		t.Fatal(err)
	}
	if len(avp.Data) != 4 {
		t.Fatalf("time AVP encoded to %d bytes, want 4", len(avp.Data))
	}
	want := uint32(when.Unix() + 2208988800)
	if got := binary.BigEndian.Uint32(avp.Data); got != want {
		t.Fatalf("encoded time = %d, want %d", got, want)
	}
}

func TestMessageMarshalUnmarshalAndAVPs(t *testing.T) {
	want := Message{
		FlgR: true, FlgP: true, Code: 272, AppID: 4, HbHID: 5, EtEID: 6,
	}
	want.SetAVP([]AVP{SetSessionID("s;1"), SetAuthSessionState(false)})

	var wire bytes.Buffer
	if err := want.MarshalTo(&wire); err != nil {
		t.Fatal(err)
	}
	var got Message
	if err := got.UnmarshalFrom(&wire); err != nil {
		t.Fatal(err)
	}
	if got.Code != want.Code || got.AppID != want.AppID || got.HbHID != want.HbHID ||
		got.EtEID != want.EtEID || got.FlgR != want.FlgR || got.FlgP != want.FlgP {
		t.Fatalf("message round trip = %#v, want %#v", got, want)
	}
	avps, err := got.GetAVP()
	if err != nil {
		t.Fatal(err)
	}
	if len(avps) != 2 {
		t.Fatalf("GetAVP() returned %d AVPs, want 2", len(avps))
	}
	if !strings.Contains(got.String(), "Command-Code  =272") {
		t.Fatalf("String() omitted command code: %q", got.String())
	}
}

func TestMessageRejectsInvalidLengthsAndCommandCode(t *testing.T) {
	var wire bytes.Buffer
	if err := (Message{Code: 0x1000000}).MarshalTo(&wire); err == nil {
		t.Fatal("MarshalTo accepted a command code wider than 24 bits")
	}
	if err := (Message{AVPs: make([]byte, 0xffffff-19)}).MarshalTo(&wire); err == nil {
		t.Fatal("MarshalTo accepted a message larger than the wire limit")
	}

	short := make([]byte, 20)
	short[0] = 1
	binary.BigEndian.PutUint32(short[0:4], 21)
	var m Message
	if err := m.UnmarshalFrom(bytes.NewReader(short)); err == nil {
		t.Fatal("UnmarshalFrom accepted a truncated message body")
	}
}

func TestGenerateAnswerByKeepsRequestAVPs(t *testing.T) {
	oldHost, oldRealm := Host, Realm
	Host, Realm = "local.example", "example"
	defer func() { Host, Realm = oldHost, oldRealm }()

	req := Message{FlgR: true, FlgP: true, Code: 272, AppID: 4, HbHID: 7, EtEID: 8}
	req.SetAVP([]AVP{SetSessionID("session"), SetAuthSessionState(true), SetUserName("user")})
	ans := req.GenerateAnswerBy(UnableToDeliver)
	if ans.FlgR || !ans.FlgP || !ans.FlgE || ans.Code != req.Code ||
		ans.AppID != req.AppID || ans.HbHID != req.HbHID || ans.EtEID != req.EtEID {
		t.Fatalf("unexpected answer header: %#v", ans)
	}
	avps, err := ans.GetAVP()
	if err != nil {
		t.Fatal(err)
	}
	codes := make(map[uint32]bool)
	for _, avp := range avps {
		codes[avp.Code] = true
	}
	for _, code := range []uint32{263, 277, 268, 264, 296} {
		if !codes[code] {
			t.Errorf("answer is missing AVP code %d", code)
		}
	}
	if codes[1] {
		t.Error("answer copied an unrelated request AVP")
	}
}

func TestBaseAVPHelpers(t *testing.T) {
	for _, tt := range []struct {
		name string
		avp  AVP
		read func(AVP) error
	}{
		{"auth-app-id", SetAuthAppID(4), func(a AVP) error { _, e := GetAuthAppID(a); return e }},
		{"session-id", SetSessionID("s"), func(a AVP) error { _, e := GetSessionID(a); return e }},
		{"origin-host", SetOriginHost("peer.example"), func(a AVP) error { _, e := GetOriginHost(a); return e }},
		{"origin-realm", SetOriginRealm("example"), func(a AVP) error { _, e := GetOriginRealm(a); return e }},
		{"destination-host", SetDestinationHost("peer.example"), func(a AVP) error { _, e := GetDestinationHost(a); return e }},
		{"destination-realm", SetDestinationRealm("example"), func(a AVP) error { _, e := GetDestinationRealm(a); return e }},
		{"user-name", SetUserName("user"), func(a AVP) error { _, e := GetUserName(a); return e }},
		{"error-message", SetErrorMessage("failure"), func(a AVP) error { _, e := GetErrorMessage(a); return e }},
		{"route-record", SetRouteRecord("proxy.example"), func(a AVP) error { _, e := GetRouteRecord(a); return e }},
		{"vendor-id", SetVendorID(123), func(a AVP) error { _, e := GetVendorID(a); return e }},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if err := tt.read(tt.avp); err != nil {
				t.Fatal(err)
			}
		})
	}

	for _, value := range []bool{false, true} {
		got, err := GetAuthSessionState(SetAuthSessionState(value))
		if err != nil || got != value {
			t.Errorf("GetAuthSessionState(%t) = %t, %v", value, got, err)
		}
	}
	if _, err := GetAuthSessionState(AVP{Code: 277, Mandatory: true, Data: []byte{0, 0, 0, 2}}); err == nil {
		t.Fatal("GetAuthSessionState accepted an undefined value")
	}

	for _, code := range []uint32{Success, 12034} {
		got, err := GetResultCode(SetResultCode(code))
		if err != nil || got != code {
			t.Errorf("GetResultCode(%d) = %d, %v", code, got, err)
		}
	}
	if vi, ai, err := GetVendorSpecAppID(SetVendorSpecAppID(10, 20)); err != nil || vi != 10 || ai != 20 {
		t.Fatalf("GetVendorSpecAppID() = %d, %d, %v", vi, ai, err)
	}
}

func TestOverwriteAVP(t *testing.T) {
	got := overwriteAVP(
		[]AVP{{Code: 1, Data: []byte("old")}, {Code: 2}},
		[]AVP{{Code: 1, Data: []byte("new")}, {Code: 3}},
	)
	if len(got) != 3 {
		t.Fatalf("got %d AVPs, want 3: %#v", len(got), got)
	}
	if string(got[0].Data) != "new" || got[1].Code != 2 || got[2].Code != 3 {
		t.Fatalf("unexpected overwritten AVPs: %#v", got)
	}
}

func TestConnectionStateAndEventErrors(t *testing.T) {
	var c Connection
	if c.State() != "closed" {
		t.Fatalf("initial state = %q, want closed", c.State())
	}
	c.update(open)
	if !c.stateIs(open) || c.State() != "open" {
		t.Fatal("state transition to open failed")
	}
	if err := (eventInit{}).exec(&c); err == nil {
		t.Fatal("eventInit unexpectedly succeeded")
	}
	if !strings.Contains((eventConnect{}).String(), "Connect") {
		t.Fatal("event String() returned an unexpected name")
	}
	if err := (eventRcvReq{}).exec(&Connection{}); err == nil {
		t.Fatal("request was accepted while connection is closed")
	}
}

func TestHandleWithoutRouteReturnsUnableToDeliver(t *testing.T) {
	const appID = 0xfedcba98
	handle := Handle(0xfedcba97, appID, 0, func(bool, []AVP) (bool, []AVP) {
		t.Fatal("registered request handler should not run for outbound request")
		return false, nil
	}, nil)
	isError, avps := handle(false, []AVP{SetSessionID("s"), SetAuthSessionState(false)})
	if !isError {
		t.Fatal("no-route response was not marked as an error")
	}
	var code uint32
	for _, avp := range avps {
		if avp.Code == 268 {
			code, _ = GetResultCode(avp)
		}
	}
	if code != UnableToDeliver {
		t.Fatalf("result code = %d, want %d", code, UnableToDeliver)
	}
}

func TestErrorFormatting(t *testing.T) {
	for _, err := range []error{
		InvalidMessage{Code: UnsupportedVersion},
		InvalidAVP{Code: InvalidAvpValue, AVP: AVP{Code: 1}, E: errors.New("bad value")},
		FailureAnswer{Code: UnableToComply, Avps: []AVP{{Code: 1}}},
		RejectRxMessage{State: "closed", ErrMsg: "not accepted"},
		TransportTxError{err: errors.New("closed")},
		notAcceptableEvent{e: eventConnect{}, s: "open"},
	} {
		if err.Error() == "" {
			t.Errorf("%T.Error() returned an empty string", err)
		}
	}
}

func TestAVPRejectsUnsupportedEncodeTypes(t *testing.T) {
	var avp AVP
	if err := avp.Encode(struct{}{}); err == nil {
		t.Fatal("Encode accepted an unsupported value type")
	}
	avp.Data = []byte{1}
	if err := avp.Decode(new(complex128)); err == nil {
		t.Fatal("Decode accepted an unsupported destination type")
	}
}
