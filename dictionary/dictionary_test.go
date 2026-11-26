package dictionary

import (
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/fkgi/diameter"
)

func TestDictionaryLoadAndMessageAPIs(t *testing.T) {
	if err := LoadDictionary(); err != nil {
		t.Fatalf("LoadDictionary() error = %v", err)
	}

	const command = "IETF/base/Capabilities-Exchange"
	msg, err := EncodeMessage(command)
	if err != nil {
		t.Fatalf("EncodeMessage(%q) error = %v", command, err)
	}
	if msg.AppID != 0 || msg.Code != 257 || !msg.FlgR {
		t.Fatalf("EncodeMessage(%q) = %+v, want AppID 0, Code 257, request", command, msg)
	}
	got, err := DecodeMessage(msg)
	if err != nil {
		t.Fatalf("DecodeMessage() error = %v", err)
	}
	if got != command {
		t.Fatalf("DecodeMessage() = %q, want %q", got, command)
	}

	if _, err := EncodeMessage("IETF/base/Unknown"); err == nil {
		t.Fatal("EncodeMessage() accepted an unknown command")
	}
	got, err = DecodeMessage(diameter.Message{Code: 0xffffff})
	if err != nil {
		t.Fatalf("DecodeMessage() for unknown command error = %v", err)
	}
	if got != "UNKNOWN(16777215)" {
		t.Fatalf("DecodeMessage() for unknown command = %q", got)
	}
}

func TestJSONIntegerValidationAndTrailingInput(t *testing.T) {
	if err := LoadDictionary(); err != nil {
		t.Fatalf("LoadDictionary() error = %v", err)
	}

	avps, err := JSONtoAVP([]byte(`{"Result-Code":4294967295}`))
	if err != nil {
		t.Fatalf("JSONtoAVP() at uint32 maximum error = %v", err)
	}
	if len(avps) != 1 {
		t.Fatalf("JSONtoAVP() returned %d AVPs, want 1", len(avps))
	}
	name, value, err := DecodeAVP(avps[0])
	if err != nil {
		t.Fatalf("DecodeAVP() error = %v", err)
	}
	if name != "Result-Code" || value != uint32(math.MaxUint32) {
		t.Fatalf("DecodeAVP() = (%q, %#v), want (Result-Code, uint32 max)", name, value)
	}

	for _, input := range []string{
		`{"Result-Code":4294967296}`,
		`{"Result-Code":-1}`,
		`{"Result-Code":1.5}`,
		`{"Result-Code":"1"}`,
		`{"Result-Code":1} {}`,
		`{"Result-Code":1} trailing`,
		`{"Result-Code":`,
	} {
		t.Run(input, func(t *testing.T) {
			if _, err := JSONtoAVP([]byte(input)); err == nil {
				t.Fatalf("JSONtoAVP(%q) succeeded, want an error", input)
			}
		})
	}

	if _, err := JSONtoAVP([]byte("{\"Result-Code\":1} \n\t")); err != nil {
		t.Fatalf("JSONtoAVP() with trailing whitespace error = %v", err)
	}
}

func TestGroupedAndMultipleAVPRoundTrip(t *testing.T) {
	if err := LoadDictionary(); err != nil {
		t.Fatalf("LoadDictionary() error = %v", err)
	}

	input := []byte(`{
		"Session-Id":["session-one","session-two"],
		"Proxy-Info":[
			{"Proxy-Host":"proxy1.example","Proxy-State":["0102","ff"]},
			{"Proxy-Host":"proxy2.example","Proxy-State":"a0"}
		]
	}`)
	avps, err := JSONtoAVP(input)
	if err != nil {
		t.Fatalf("JSONtoAVP() error = %v", err)
	}
	if len(avps) != 4 {
		t.Fatalf("JSONtoAVP() returned %d top-level AVPs, want 4", len(avps))
	}

	encoded, err := AVPtoJSON(avps)
	if err != nil {
		t.Fatalf("AVPtoJSON() error = %v", err)
	}
	var got, want map[string]any
	if err := json.Unmarshal(encoded, &got); err != nil {
		t.Fatalf("unmarshal AVPtoJSON() result: %v", err)
	}
	if err := json.Unmarshal(input, &want); err != nil {
		t.Fatalf("unmarshal test input: %v", err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("AVPtoJSON(JSONtoAVP(input)) = %#v, want %#v", got, want)
	}
}

func TestScalarAVPConverters(t *testing.T) {
	tests := []struct {
		name   string
		input  any
		encode func(any, *diameter.AVP) error
		decode func(*diameter.AVP) (any, error)
		want   any
	}{
		{"octet string", "00ff", encOctetString, decOctetString, "00ff"},
		{"integer32", json.Number("-2147483648"), encInteger32, decInteger32, int32(-2147483648)},
		{"integer64", json.Number("9223372036854775807"), encInteger64, decInteger64, int64(9223372036854775807)},
		{"unsigned32", json.Number("4294967295"), encUnsigned32, decUnsigned32, uint32(math.MaxUint32)},
		{"unsigned64", json.Number("18446744073709551615"), encUnsigned64, decUnsigned64, uint64(math.MaxUint64)},
		{"float32", json.Number("1.25"), encFloat32, decFloat32, float32(1.25)},
		{"float64", json.Number("1.25"), encFloat64, decFloat64, float64(1.25)},
		{"address", "2001:db8::1", encAddress, decAddress, "2001:db8::1"},
		{"UTF8 string", "hello", encUTF8String, decUTF8String, "hello"},
		{"Diameter identity", "peer.example", encDiameterIdentity, decDiameterIdentity, "peer.example"},
		{"Diameter URI", "aaa://peer.example", encDiameterURI, decDiameterURI, "aaa://peer.example"},
		{
			"enumerated", "enabled",
			func(v any, a *diameter.AVP) error {
				return encEnumerated(v, a, map[string]int32{"enabled": 1})
			},
			func(a *diameter.AVP) (any, error) {
				return decEnumerated(a, map[int32]string{1: "enabled"})
			},
			"enabled",
		},
		{
			"IP filter rule", diameter.IPFilterRule("permit in ip from any to any"),
			encIPFilterRule, decIPFilterRule,
			diameter.IPFilterRule("permit in ip from any to any"),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			avp := &diameter.AVP{}
			if err := tt.encode(tt.input, avp); err != nil {
				t.Fatalf("encode: %v", err)
			}
			got, err := tt.decode(avp)
			if err != nil {
				t.Fatalf("decode: %v", err)
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("round trip = %#v, want %#v", got, tt.want)
			}
		})
	}

	var timeAVP diameter.AVP
	if err := encTime("2024-01-02T03:04:05Z", &timeAVP); err != nil {
		t.Fatalf("encode time: %v", err)
	}
	if len(timeAVP.Data) != 4 {
		t.Fatalf("encoded time has %d bytes, want 4", len(timeAVP.Data))
	}
}

func TestScalarAVPConvertersRejectInvalidValues(t *testing.T) {
	tests := []struct {
		name   string
		input  any
		encode func(any, *diameter.AVP) error
	}{
		{"bad octet string", "xyz", encOctetString},
		{"integer32 overflow", json.Number("2147483648"), encInteger32},
		{"unsigned64 negative", json.Number("-1"), encUnsigned64},
		{"float32 overflow", json.Number("3.5e38"), encFloat32},
		{"float64 overflow", json.Number("1e309"), encFloat64},
		{"bad address", "not-an-address", encAddress},
		{"bad time", "not-a-time", encTime},
		{"bad identity", "bad identity", encDiameterIdentity},
		{"bad URI", "not-a-uri", encDiameterURI},
		{"bad enumerated", "missing", func(v any, a *diameter.AVP) error {
			return encEnumerated(v, a, map[string]int32{"known": 1})
		}},
		{"bad IP filter type", "permit in ip", encIPFilterRule},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := tt.encode(tt.input, &diameter.AVP{}); err == nil {
				t.Fatalf("encoder accepted invalid value %#v", tt.input)
			}
		})
	}
}

func TestDictionaryNameAndUnknownAVP(t *testing.T) {
	if err := LoadDictionary(); err != nil {
		t.Fatal(err)
	}
	if got := GetApplicationName(0); got != "base" {
		t.Fatalf("GetApplicationName(0) = %q, want base", got)
	}
	if got := GetApplicationName(999999); got != "UNKNOWN(999999)" {
		t.Fatalf("GetApplicationName(999999) = %q", got)
	}

	name, value, err := DecodeAVP(diameter.AVP{Code: 0xfedcba98, VendorID: 0xfedcba97, Data: []byte{0, 0xff}})
	if err != nil {
		t.Fatal(err)
	}
	if name != "UNKNOWN(4275878552)" || value != "00ff" {
		t.Fatalf("DecodeAVP() = (%q, %#v), want unknown code and hex value", name, value)
	}
}

func TestAppendDictionaryRejectsMalformedXML(t *testing.T) {
	if err := AppendDictionary([]byte(`<dictionary><vendor>`)); err == nil {
		t.Fatal("AppendDictionary accepted malformed XML")
	}
}

func TestHTTPAndDiameterErrorHelpers(t *testing.T) {
	httpRec := httptest.NewRecorder()
	httpErr("/test", []byte(`{}`), 400, "bad request", "invalid input", httpRec)
	if httpRec.Code != 400 || httpRec.Header().Get("Content-Type") != "application/problem+json" {
		t.Fatalf("httpErr response = status %d, content type %q", httpRec.Code, httpRec.Header().Get("Content-Type"))
	}

	isError, avps := diameterErr(
		"/test", nil, 0, nil,
		[]diameter.AVP{diameter.SetSessionID("session"), diameter.SetAuthSessionState(false), diameter.SetUserName("user")},
		diameter.UnableToDeliver, errors.New("unavailable"))
	if !isError {
		t.Fatal("diameterErr did not mark the answer as an error")
	}
	codes := make(map[uint32]bool)
	for _, avp := range avps {
		codes[avp.Code] = true
	}
	for _, code := range []uint32{263, 277, 268, 264, 296, 281} {
		if !codes[code] {
			t.Errorf("diameterErr omitted AVP code %d", code)
		}
	}
	if codes[1] {
		t.Error("diameterErr preserved an unrelated request AVP")
	}
}

func TestTraceMessageVerbose(t *testing.T) {
	if err := LoadDictionary(); err != nil {
		t.Fatal(err)
	}
	msg := diameter.Message{
		FlgR: true, FlgP: true, Code: 257, HbHID: 0x12, EtEID: 0x34,
	}
	msg.SetAVP([]diameter.AVP{diameter.SetSessionID("session")})
	got := TraceMessageVarbose("> ", msg)
	for _, want := range []string{"Capabilities-Exchange-Request", "Hop-by-Hop-ID=0x12", "Session-Id: session"} {
		if !strings.Contains(got, want) {
			t.Errorf("TraceMessageVarbose() missing %q:\n%s", want, got)
		}
	}
}

func TestRegisteredHTTPHandler(t *testing.T) {
	if err := LoadDictionary(); err != nil {
		t.Fatal(err)
	}
	oldMux := http.DefaultServeMux
	http.DefaultServeMux = http.NewServeMux()
	t.Cleanup(func() { http.DefaultServeMux = oldMux })

	registerHandler(nil, "/test/command", 900001, 900002, 0, nil)
	for _, tt := range []struct {
		name       string
		body       string
		wantStatus int
	}{
		{name: "valid request", body: `{"Session-Id":"session"}`, wantStatus: http.StatusOK},
		{name: "invalid JSON", body: `{`, wantStatus: http.StatusBadRequest},
	} {
		t.Run(tt.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodPost, "/test/command", strings.NewReader(tt.body))
			http.DefaultServeMux.ServeHTTP(rec, req)
			if rec.Code != tt.wantStatus {
				t.Fatalf("HTTP status = %d, want %d: %s", rec.Code, tt.wantStatus, rec.Body.String())
			}
			if tt.wantStatus == http.StatusOK && rec.Header().Get("Content-Type") != "application/json" {
				t.Fatalf("content type = %q, want application/json", rec.Header().Get("Content-Type"))
			}
			if tt.wantStatus == http.StatusBadRequest && rec.Header().Get("Content-Type") != "application/problem+json" {
				t.Fatalf("content type = %q, want application/problem+json", rec.Header().Get("Content-Type"))
			}
		})
	}
}

func TestRegisterHandlerBuildsRoutesFromDictionary(t *testing.T) {
	oldData := Data
	oldMux := http.DefaultServeMux
	http.DefaultServeMux = http.NewServeMux()
	Data = make(map[uint32]VendorInfo, len(oldData)+1)
	for id, info := range oldData {
		Data[id] = info
	}
	Data[900010] = VendorInfo{
		Name: "test-vendor",
		Application: map[uint32]AppInfo{
			900011: {
				Name:    "test-app",
				Command: map[uint32]string{900012: "Test-Command"},
			},
		},
		AVP: map[uint32]AvpInfo{},
	}
	t.Cleanup(func() {
		Data = oldData
		_ = LoadDictionary()
		http.DefaultServeMux = oldMux
	})
	if err := LoadDictionary(); err != nil {
		t.Fatal(err)
	}

	RegisterHandler(nil, "/api/", nil)
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/test-vendor/test-app/Test-Command", strings.NewReader(`{}`))
	http.DefaultServeMux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("registered route returned status %d: %s", rec.Code, rec.Body.String())
	}
	if rec.Header().Get("Content-Type") != "application/json" {
		t.Fatalf("registered route content type = %q", rec.Header().Get("Content-Type"))
	}
	avps, err := JSONtoAVP(rec.Body.Bytes())
	if err != nil {
		t.Fatalf("response JSON is not valid Diameter AVP JSON: %v", err)
	}
	var result uint32
	for _, avp := range avps {
		if avp.Code == 268 || avp.Code == 297 {
			result, err = diameter.GetResultCode(avp)
			if err != nil {
				t.Fatal(err)
			}
			break
		}
	}
	if result != diameter.UnableToDeliver {
		t.Fatalf("response Result-Code = %d, want UnableToDeliver", result)
	}

	missing := httptest.NewRecorder()
	http.DefaultServeMux.ServeHTTP(missing, httptest.NewRequest(http.MethodGet, "/missing", nil))
	if missing.Code != http.StatusNotFound {
		t.Fatalf("unknown route status = %d, want 404", missing.Code)
	}
}
