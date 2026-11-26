package sctp

import (
	"encoding/binary"
	"net"
	"syscall"
	"testing"
)

func TestSCTPAddrNetworkAndString(t *testing.T) {
	tests := []struct {
		name string
		addr SCTPAddr
		want string
	}{
		{"ipv4", SCTPAddr{IP: []net.IP{net.IPv4(192, 0, 2, 1)}, Port: 3868}, "192.0.2.1:3868"},
		{"ipv6", SCTPAddr{IP: []net.IP{net.ParseIP("2001:db8::1")}, Port: 3868}, "[2001:db8::1]:3868"},
		{
			"multiple addresses",
			SCTPAddr{IP: []net.IP{net.IPv4(192, 0, 2, 1), net.ParseIP("2001:db8::1")}, Port: 9},
			"192.0.2.1/[2001:db8::1]:9",
		},
		{"no address", SCTPAddr{Port: 9}, "9"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.addr.Network(); got != "sctp" {
				t.Errorf("Network() = %q, want %q", got, "sctp")
			}
			if got := tt.addr.String(); got != tt.want {
				t.Errorf("String() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestSCTPAddrRawBytes(t *testing.T) {
	tests := []struct {
		name       string
		addr       SCTPAddr
		sockaddrSz int
		family     uint16
		addresses  []net.IP
	}{
		{
			name: "ipv4", addr: SCTPAddr{IP: []net.IP{net.IPv4(192, 0, 2, 1), net.IPv4(198, 51, 100, 2)}, Port: 3868},
			sockaddrSz: 16, family: syscall.AF_INET,
			addresses: []net.IP{net.IPv4(192, 0, 2, 1), net.IPv4(198, 51, 100, 2)},
		},
		{
			name: "ipv6", addr: SCTPAddr{IP: []net.IP{net.ParseIP("2001:db8::1"), net.ParseIP("2001:db8::2")}, Port: 1234},
			sockaddrSz: 28, family: syscall.AF_INET6,
			addresses: []net.IP{net.ParseIP("2001:db8::1"), net.ParseIP("2001:db8::2")},
		},
		{
			name: "wildcard", addr: SCTPAddr{Port: 65535},
			sockaddrSz: 16, family: syscall.AF_INET,
			addresses: []net.IP{net.IPv4zero},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			raw := tt.addr.rawBytes()
			if want := len(tt.addresses) * tt.sockaddrSz; len(raw) != want {
				t.Fatalf("rawBytes() length = %d, want %d", len(raw), want)
			}
			for i, ip := range tt.addresses {
				addr := raw[i*tt.sockaddrSz : (i+1)*tt.sockaddrSz]
				if got := binary.LittleEndian.Uint16(addr[:2]); got != tt.family {
					t.Errorf("address %d family = %d, want %d", i, got, tt.family)
				}
				if got := binary.BigEndian.Uint16(addr[2:4]); got != uint16(tt.addr.Port) {
					t.Errorf("address %d port = %d, want %d", i, got, tt.addr.Port)
				}
				offset := 4
				wantIP := ip.To4()
				if tt.family == syscall.AF_INET6 {
					offset = 8
					wantIP = ip.To16()
				}
				if string(addr[offset:offset+len(wantIP)]) != string(wantIP) {
					t.Errorf("address %d IP bytes = %v, want %v", i, addr[offset:offset+len(wantIP)], wantIP)
				}
			}
		})
	}
}
