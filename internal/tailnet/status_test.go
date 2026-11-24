package tailnet

import "testing"

const sample = `{
  "BackendState": "Running",
  "MagicDNSSuffix": "example.ts.net",
  "Self": {
    "HostName": "homelab", "DNSName": "homelab.example.ts.net.", "OS": "linux",
    "UserID": 1, "TailscaleIPs": ["100.64.0.1"], "Tags": ["tag:fleet"],
    "Online": true, "Relay": "lhr", "LastSeen": "0001-01-01T00:00:00Z"
  },
  "Peer": {
    "nodekey:a": {
      "HostName": "Someone's MacBook", "DNSName": "macbook.example.ts.net.", "OS": "macOS",
      "UserID": 2, "TailscaleIPs": ["100.64.0.2"], "Online": true,
      "CurAddr": "192.168.0.18:41641", "Relay": "lhr",
      "LastSeen": "2026-11-20T10:00:00Z", "KeyExpiry": "2027-01-01T00:00:00Z"
    },
    "nodekey:b": {
      "HostName": "vps", "DNSName": "vps.example.ts.net.", "OS": "linux",
      "UserID": 2, "TailscaleIPs": ["100.64.0.3"], "Online": false, "Relay": "hel",
      "LastSeen": "2026-10-07T13:54:26Z", "ExitNodeOption": true,
      "sshHostKeys": ["ssh-ed25519 AAAA"]
    }
  },
  "User": {
    "1": {"LoginName": "tagged-devices"},
    "2": {"LoginName": "me@github"}
  }
}`

func TestParse(t *testing.T) {
	s, err := Parse([]byte(sample))
	if err != nil {
		t.Fatal(err)
	}
	if s.Suffix != "example.ts.net" || !s.Self.Self || s.Self.Connection != "" || s.Self.Owner != "" {
		t.Errorf("self: %+v", s.Self)
	}
	peers := map[string]Peer{}
	for _, p := range s.Peers {
		peers[p.Host] = p
	}
	mac, ok := peers["macbook"]
	if !ok {
		t.Fatalf("the MacBook should be named from its DNS name, got %v", peers)
	}
	if mac.Owner != "me@github" || mac.Connection != "direct 192.168.0.18:41641" || mac.TailscaleSSH || mac.KeyExpiry == nil {
		t.Errorf("macbook: %+v", mac)
	}
	vps := peers["vps"]
	if vps.Online || !vps.TailscaleSSH || vps.Connection != "" || vps.LastSeen == nil || !vps.ExitNodeOption {
		t.Errorf("vps: %+v", vps)
	}
	if len(s.All()) != 3 || !s.All()[0].Self {
		t.Error("All should be this machine and then its peers")
	}
}

func TestParseStopped(t *testing.T) {
	if _, err := Parse([]byte(`{"BackendState": "Stopped"}`)); err == nil {
		t.Error("a stopped tailscale should be an error")
	}
}
