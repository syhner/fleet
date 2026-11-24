package render

import (
	"strings"
	"testing"
	"time"

	"github.com/syhner/fleet/internal/fleet"
	"github.com/syhner/fleet/internal/nixcheck"
	"github.com/syhner/fleet/internal/remote"
	"github.com/syhner/fleet/internal/rexcheck"
	"github.com/syhner/fleet/internal/tailnet"
)

func TestTable(t *testing.T) {
	now := time.Date(2026, 11, 24, 12, 0, 0, 0, time.UTC)
	seen := now.Add(-48 * 24 * time.Hour)
	report := &fleet.Report{
		Nix:     true,
		Rex:     true,
		Columns: []string{"revision", "reboot", "failed"},
		Machines: []*fleet.Machine{
			{
				Name: "homelab", Managed: true,
				Peer: &tailnet.Peer{Host: "homelab", OS: "linux", Online: true},
				Nix:  &nixcheck.Info{Revision: "63e6d34b8cea", Known: true, Behind: 16, Reboot: "no"},
				Probes: []remote.Result{
					{Name: "revision", Value: "63e6d34b8cea", Status: remote.OK},
					{Name: "reboot", Value: "no", Status: remote.OK},
					{Name: "failed", Value: "2", Status: remote.Warn, Code: 1},
				},
				Rex: &rexcheck.Info{State: rexcheck.Yes, Sessions: make([]rexcheck.Session, 2)},
			},
			{
				Name: "vps", Managed: true,
				Peer: &tailnet.Peer{Host: "vps", OS: "linux", LastSeen: &seen},
			},
			{Name: "desktop", Managed: true},
			{
				Name: "iphone",
				Peer: &tailnet.Peer{Host: "iphone", OS: "iOS", Online: true},
				Rex:  &rexcheck.Info{State: rexcheck.No},
			},
		},
	}
	var out strings.Builder
	Printer{W: &out, Now: now}.Table(report)
	want := `HOST     OS     ONLINE          REVISION  BEHIND  REBOOT  FAILED  REX
homelab  linux  yes             63e6d34   16      no      2       yes, 2 sessions
vps      linux  48d ago
desktop  –      not on tailnet

other devices
iphone   iOS    yes                                               –
`
	if out.String() != want {
		t.Errorf("got:\n%s\nwant:\n%s", out.String(), want)
	}
}

func TestBehind(t *testing.T) {
	cases := map[string]nixcheck.Info{
		"0":              {Revision: "a", Known: true},
		"3 (1 ahead)":    {Revision: "a", Known: true, Ahead: 1, Behind: 3},
		"unknown commit": {Revision: "a"},
	}
	for want, info := range cases {
		if got := behindCell(&info).text; got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	}
}
