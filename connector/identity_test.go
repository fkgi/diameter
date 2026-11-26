package connector

import (
	"net"
	"reflect"
	"testing"
)

func TestResolveIdentityNumericHost(t *testing.T) {
	tests := []struct {
		name  string
		input string
		want  struct {
			scheme string
			host   string
			realm  string
			ip     net.IP
			port   int
		}
	}{
		{
			name:  "explicit transport realm and port",
			input: "sctp://example.net/127.0.0.1:1234",
			want: struct {
				scheme string
				host   string
				realm  string
				ip     net.IP
				port   int
			}{"sctp", "127.0.0.1", "example.net", net.IPv4(127, 0, 0, 1), 1234},
		},
		{
			name:  "defaults",
			input: "127.0.0.1",
			want: struct {
				scheme string
				host   string
				realm  string
				ip     net.IP
				port   int
			}{"tcp", "127.0.0.1", "0.0.1", net.IPv4(127, 0, 0, 1), 3868},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			scheme, host, realm, ips, port, err := ResolveIdentity(tt.input)
			if err != nil {
				t.Fatalf("ResolveIdentity(%q): %v", tt.input, err)
			}
			if scheme != tt.want.scheme || host.String() != tt.want.host ||
				realm.String() != tt.want.realm || port != tt.want.port {
				t.Fatalf("ResolveIdentity(%q) = (%q, %q, %q, _, %d), want (%q, %q, %q, _, %d)",
					tt.input, scheme, host, realm, port,
					tt.want.scheme, tt.want.host, tt.want.realm, tt.want.port)
			}
			if !reflect.DeepEqual(ips, []net.IP{tt.want.ip}) {
				t.Fatalf("resolved IPs = %v, want [%v]", ips, tt.want.ip)
			}
		})
	}
}

func TestResolveIdentityRejectsBeforeLookup(t *testing.T) {
	tests := []struct {
		input string
		want  string
	}{
		{"", "invalid id text"},
		{"tcp://bad_host.example", "invalid id text"},
		{"host", "domain part not found in hostname"},
		{"example.net/127.0.0.1:65536", "invalid port number"},
	}

	for _, tt := range tests {
		t.Run(tt.input, func(t *testing.T) {
			_, _, _, _, _, err := ResolveIdentity(tt.input)
			if err == nil || err.Error() != tt.want {
				t.Fatalf("ResolveIdentity(%q) error = %v, want %q", tt.input, err, tt.want)
			}
		})
	}
}
