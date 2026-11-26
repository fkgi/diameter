package main

import (
	"regexp"
	"testing"

	"github.com/fkgi/diameter"
)

func TestLoadRouteRejectsInvalidXMLAndValues(t *testing.T) {
	tests := []struct {
		name string
		xml  string
	}{
		{
			name: "malformed XML",
			xml:  `<router><group name="group.example"></router>`,
		},
		{
			name: "invalid destination",
			xml:  `<router><route destination="bad identity"></route></router>`,
		},
		{
			name: "invalid peer",
			xml:  `<router><group name="group.example"><peer>bad identity</peer></group></router>`,
		},
		{
			name: "invalid condition regexp",
			xml:  `<router><route destination="dest.example"><condition param="$command">[</condition></route></router>`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := loadRoute([]byte(tt.xml)); err == nil {
				t.Fatalf("loadRoute() unexpectedly accepted %q", tt.xml)
			}
		})
	}
}

func TestLoadRouteStaticDestination(t *testing.T) {
	oldGroups, oldRoutes := groups, routes
	t.Cleanup(func() {
		groups, routes = oldGroups, oldRoutes
	})

	xml := `<router><route destination="dest.example"></route></router>`
	if err := loadRoute([]byte(xml)); err != nil {
		t.Fatalf("loadRoute() error = %v", err)
	}

	got := getDestination(diameter.Message{FlgR: true, Code: 316, AppID: 16777251})
	if len(got) != 1 || got[0] != diameter.Identity("dest.example") {
		t.Fatalf("getDestination() = %v, want [dest.example]", got)
	}
}

func TestGetDestinationIncludesGroupPeersAndUnconditionedRoutes(t *testing.T) {
	oldGroups, oldRoutes := groups, routes
	t.Cleanup(func() {
		groups, routes = oldGroups, oldRoutes
	})

	config := `<router>
		<group name="pool.example">
			<peer>peer-one.example</peer>
			<peer>peer-two.example</peer>
		</group>
		<route destination="pool.example"></route>
		<route destination="other.example"></route>
	</router>`
	if err := loadRoute([]byte(config)); err != nil {
		t.Fatal(err)
	}

	got := getDestination(diameter.Message{FlgR: true, Code: 257})
	if len(got) != 3 {
		t.Fatalf("getDestination() returned %v, want two pool peers and one static peer", got)
	}
	found := map[diameter.Identity]bool{}
	for _, peer := range got {
		found[peer] = true
	}
	if !found["peer-one.example"] || !found["peer-two.example"] || !found["other.example"] {
		t.Fatalf("getDestination() returned %v, want both configured peers", got)
	}

	got = getDestination(diameter.Message{FlgR: true, Code: 280})
	if len(got) != 3 {
		t.Fatalf("unconditioned routes returned %v for another command", got)
	}
}

func TestCheckValue(t *testing.T) {
	digits := regexp.MustCompile(`^42$`)
	words := regexp.MustCompile(`^hello$`)

	tests := []struct {
		name  string
		value any
		reg   *regexp.Regexp
		want  bool
	}{
		{name: "string match", value: "hello", reg: words, want: true},
		{name: "string miss", value: "goodbye", reg: words, want: false},
		{name: "int32 match", value: int32(42), reg: digits, want: true},
		{name: "uint64 match", value: uint64(42), reg: digits, want: true},
		{name: "slice match", value: []any{"no", "hello"}, reg: words, want: true},
		{name: "slice miss", value: []any{"no", "goodbye"}, reg: words, want: false},
		{name: "unsupported type", value: true, reg: words, want: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := checkValue(tt.value, tt.reg); got != tt.want {
				t.Fatalf("checkValue(%v) = %t, want %t", tt.value, got, tt.want)
			}
		})
	}
}

func TestCheckAVPPath(t *testing.T) {
	re := regexp.MustCompile(`^hello$`)
	root := map[string]any{
		"Session": map[string]any{
			"Name": "hello",
		},
	}

	if !checkAVP(root, []string{"Session", "Name"}, re) {
		t.Fatal("checkAVP() rejected a matching nested AVP")
	}
	if checkAVP(root, []string{"Session", "Missing"}, re) {
		t.Fatal("checkAVP() accepted a missing AVP")
	}
	if checkAVP(root, []string{"Missing"}, re) {
		t.Fatal("checkAVP() accepted a missing root AVP")
	}
}
