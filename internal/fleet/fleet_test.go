package fleet

import (
	"strings"
	"testing"

	"github.com/syhner/fleet/internal/config"
	"github.com/syhner/fleet/internal/tailnet"
)

func TestSelect(t *testing.T) {
	peer := func(host, os string, online bool, tags ...string) *tailnet.Peer {
		return &tailnet.Peer{Host: host, OS: os, Online: online, Tags: tags}
	}
	r := &Report{Machines: []*Machine{
		{Name: "homelab", Managed: true, Peer: peer("homelab", "linux", true, "tag:fleet")},
		{Name: "macbook", Managed: true, Peer: peer("macbook", "macOS", true, "tag:fleet")},
		{Name: "vps", Managed: true, Peer: peer("vps", "linux", false)},
		{Name: "desktop", Managed: true},
		{Name: "iphone", Peer: peer("iphone", "iOS", true)},
	}}
	names := func(ms []*Machine) string {
		var out []string
		for _, m := range ms {
			out = append(out, m.Name)
		}
		return strings.Join(out, ",")
	}
	linux := config.Match{OS: config.StringList{"linux"}}
	cases := []struct {
		globs           []string
		matches         []config.Match
		online, offline string
	}{
		{nil, nil, "homelab,macbook", "vps"},
		{nil, []config.Match{linux}, "homelab", "vps"},
		{[]string{"mac*"}, nil, "macbook", ""},
		{[]string{"home*", "vps"}, []config.Match{{}, linux}, "homelab", "vps"},
		{[]string{"iphone"}, nil, "", ""},
	}
	for _, c := range cases {
		online, offline := r.Select(c.globs, c.matches...)
		if names(online) != c.online || names(offline) != c.offline {
			t.Errorf("%v %v: got %s / %s, want %s / %s", c.globs, c.matches, names(online), names(offline), c.online, c.offline)
		}
	}
}
