// Package render prints a report as a table, or one machine in detail.
package render

import (
	"fmt"
	"io"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/syhner/fleet/internal/fleet"
	"github.com/syhner/fleet/internal/nixcheck"
	"github.com/syhner/fleet/internal/remote"
	"github.com/syhner/fleet/internal/rexcheck"
)

// Style is how a cell is coloured.
type Style int

const (
	Plain Style = iota
	Dim
	Warn
	Bad
)

type cell struct {
	text  string
	style Style
}

// Printer writes with or without colour.
type Printer struct {
	W     io.Writer
	Color bool
	Now   time.Time
}

func (p Printer) paint(c cell) string {
	if !p.Color {
		return c.text
	}
	switch c.style {
	case Dim:
		return "\x1b[2m" + c.text + "\x1b[0m"
	case Warn:
		return "\x1b[33m" + c.text + "\x1b[0m"
	case Bad:
		return "\x1b[31m" + c.text + "\x1b[0m"
	}
	return c.text
}

// Table prints every machine, one per row, with the unmanaged ones in a
// group of their own.
func (p Printer) Table(r *fleet.Report) {
	header := []string{"HOST", "OS", "ONLINE"}
	if r.Nix {
		header = append(header, "REVISION", "BEHIND", "REBOOT")
	}
	custom := customColumns(r)
	for _, name := range custom {
		header = append(header, strings.ToUpper(name))
	}
	if r.Rex {
		header = append(header, "REX")
	}

	var managed, others [][]cell
	for _, m := range r.Machines {
		row := p.row(r, m, custom)
		if m.Managed {
			managed = append(managed, row)
		} else {
			others = append(others, row)
		}
	}

	widths := make([]int, len(header))
	for i, h := range header {
		widths[i] = len(h)
	}
	for _, row := range append(append([][]cell{}, managed...), others...) {
		for i, c := range row {
			widths[i] = max(widths[i], utf8.RuneCountInString(c.text))
		}
	}

	headerCells := make([]cell, len(header))
	for i, h := range header {
		headerCells[i] = cell{text: h}
	}
	p.line(headerCells, widths)
	for _, row := range managed {
		p.line(row, widths)
	}
	if len(others) > 0 && len(managed) > 0 {
		fmt.Fprintln(p.W)
		fmt.Fprintln(p.W, p.paint(cell{"other devices", Dim}))
	}
	for _, row := range others {
		p.line(row, widths)
	}
}

func (p Printer) line(row []cell, widths []int) {
	var b strings.Builder
	for i, c := range row {
		b.WriteString(p.paint(c))
		if i < len(row)-1 {
			b.WriteString(strings.Repeat(" ", widths[i]-utf8.RuneCountInString(c.text)+2))
		}
	}
	fmt.Fprintln(p.W, strings.TrimRight(b.String(), " "))
}

func (p Printer) row(r *fleet.Report, m *fleet.Machine, custom []string) []cell {
	row := []cell{{text: m.Name}}
	if m.Peer == nil {
		row = append(row, cell{"–", Dim}, cell{"not on tailnet", Warn})
	} else {
		row = append(row, cell{text: m.Peer.OS}, p.online(m))
	}
	if r.Nix {
		row = append(row, nixCells(m)...)
	}
	for _, name := range custom {
		row = append(row, probeCell(m, name))
	}
	if r.Rex {
		row = append(row, rexCell(m.Rex))
	}
	return row
}

func (p Printer) online(m *fleet.Machine) cell {
	if m.Peer.Online {
		return cell{text: "yes"}
	}
	if m.Peer.LastSeen == nil {
		return cell{"never seen", Dim}
	}
	return cell{Ago(p.Now, *m.Peer.LastSeen), Dim}
}

func nixCells(m *fleet.Machine) []cell {
	if m.Nix != nil {
		return []cell{revisionCell(m.Nix), behindCell(m.Nix), rebootCell(m.Nix.Reboot)}
	}
	if r, ok := m.Probe(nixcheck.Revision.Name); ok {
		// It ran but didn't give a revision.
		reboot := cell{}
		if rb, ok := m.Probe(nixcheck.Reboot.Name); ok && rb.Status != remote.Unknown {
			reboot = rebootCell(rb.Value)
		}
		if r.Status == remote.Unknown {
			return []cell{{"?", Dim}, {"?", Dim}, {"?", Dim}}
		}
		return []cell{{"none", Bad}, {"?", Dim}, reboot}
	}
	return []cell{{}, {}, {}}
}

func revisionCell(info *nixcheck.Info) cell {
	if info.Revision == "" {
		return cell{"none", Bad}
	}
	text := Short(info.Revision)
	if info.Dirty {
		return cell{text + "-dirty", Warn}
	}
	return cell{text: text}
}

func behindCell(info *nixcheck.Info) cell {
	switch {
	case info.Revision == "":
		return cell{"?", Dim}
	case !info.Known:
		return cell{"unknown commit", Warn}
	case info.Ahead > 0 && info.Behind > 0:
		return cell{fmt.Sprintf("%d (%d ahead)", info.Behind, info.Ahead), Warn}
	case info.Ahead > 0:
		return cell{fmt.Sprintf("0 (%d ahead)", info.Ahead), Warn}
	case info.Behind > 0:
		return cell{fmt.Sprint(info.Behind), Warn}
	}
	return cell{text: "0"}
}

func rebootCell(value string) cell {
	switch value {
	case "yes":
		return cell{"yes", Warn}
	case "no":
		return cell{text: "no"}
	case "":
		return cell{"?", Dim}
	}
	return cell{"–", Dim}
}

func probeCell(m *fleet.Machine, name string) cell {
	r, ok := m.Probe(name)
	if !ok {
		return cell{}
	}
	value, _, _ := strings.Cut(r.Value, "\n")
	if utf8.RuneCountInString(value) > 30 {
		value = string([]rune(value)[:29]) + "…"
	}
	switch r.Status {
	case remote.Unknown:
		return cell{"?", Dim}
	case remote.Warn:
		return cell{orDash(value), Warn}
	case remote.Error:
		return cell{orDash(value), Bad}
	}
	return cell{text: orDash(value)}
}

func rexCell(info *rexcheck.Info) cell {
	if info == nil {
		return cell{}
	}
	switch info.State {
	case rexcheck.Yes:
		switch n := len(info.Sessions); n {
		case 0:
			return cell{text: "yes"}
		case 1:
			return cell{text: "yes, 1 session"}
		default:
			return cell{text: fmt.Sprintf("yes, %d sessions", n)}
		}
	case rexcheck.Refused:
		return cell{"refused", Dim}
	}
	return cell{"–", Dim}
}

// customColumns are the probes that aren't built in.
func customColumns(r *fleet.Report) []string {
	var out []string
	for _, name := range r.Columns {
		if r.Nix && (name == nixcheck.Revision.Name || name == nixcheck.Reboot.Name) {
			continue
		}
		out = append(out, name)
	}
	return out
}

// Notes prints why probes couldn't run, once per machine, and the report's
// warnings.
func (p Printer) Notes(w io.Writer, r *fleet.Report) {
	for _, m := range r.Machines {
		for _, res := range m.Probes {
			if res.Status == remote.Unknown && res.Err != "" && res.Err != "offline" {
				fmt.Fprintf(w, "%s: couldn't run its probes: %s\n", m.Name, res.Err)
				break
			}
		}
	}
	for _, warning := range r.Warnings {
		fmt.Fprintf(w, "warning: %s\n", warning)
	}
}

// Show prints everything known about one machine.
func (p Printer) Show(r *fleet.Report, m *fleet.Machine) {
	var rows [][2]string
	add := func(k, v string) {
		if v != "" {
			rows = append(rows, [2]string{k, v})
		}
	}
	add("name", m.Name)
	if m.Peer == nil {
		add("tailnet", "not on the tailnet")
	} else {
		peer := m.Peer
		add("dns name", peer.DNSName)
		add("addresses", strings.Join(peer.IPs, ", "))
		add("os", peer.OS)
		if peer.Self {
			add("online", "yes (this machine)")
		} else {
			add("online", p.online(m).text)
		}
		add("connection", peer.Connection)
		add("tags", strings.Join(peer.Tags, ", "))
		add("owner", peer.Owner)
		// Tailscale doesn't say whether this machine serves it.
		if !peer.Self {
			add("tailscale ssh", yesNo(peer.TailscaleSSH))
		}
		if peer.ExitNodeOption {
			add("exit node", "offered")
		}
		if peer.KeyExpiry != nil {
			add("key expiry", peer.KeyExpiry.Local().Format("2006-01-02")+" ("+In(p.Now, *peer.KeyExpiry)+")")
		}
	}
	add("managed", yesNo(m.Managed))
	add("configuration", m.Configuration)
	if m.Nix != nil {
		add("revision", m.Nix.Revision+map[bool]string{true: " (dirty)"}[m.Nix.Dirty])
		add("behind", behindCell(m.Nix).text)
		add("reboot", rebootCell(m.Nix.Reboot).text)
	}
	if m.Rex != nil {
		rex := string(m.Rex.State)
		if m.Rex.Endpoint != "" {
			rex += " at " + m.Rex.Endpoint
		}
		add("rex", rex)
		for _, s := range m.Rex.Sessions {
			label := s.Label
			if label == "" {
				label = "(no label)"
			}
			add("  session", label+"  "+s.ID)
		}
		if m.Rex.State != rexcheck.Yes {
			add("  detail", m.Rex.Detail)
		}
	}

	width := 0
	for _, row := range rows {
		width = max(width, len(row[0]))
	}
	for _, row := range rows {
		fmt.Fprintf(p.W, "%-*s  %s\n", width, row[0], row[1])
	}

	if len(m.Probes) > 0 {
		fmt.Fprintln(p.W)
		fmt.Fprintln(p.W, "probes")
		for _, res := range m.Probes {
			status := cell{text: string(res.Status)}
			switch res.Status {
			case remote.Warn:
				status.style = Warn
			case remote.Error:
				status.style = Bad
			case remote.Unknown:
				status.style = Dim
			}
			fmt.Fprintf(p.W, "  %s: %s", res.Name, p.paint(status))
			if res.Code >= 0 {
				fmt.Fprintf(p.W, " (exit %d)", res.Code)
			}
			fmt.Fprintln(p.W)
			if res.Err != "" {
				fmt.Fprintf(p.W, "    %s\n", res.Err)
			}
			for _, line := range nonEmptyLines(res.Value) {
				fmt.Fprintf(p.W, "    %s\n", line)
			}
			for _, line := range nonEmptyLines(res.Stderr) {
				fmt.Fprintf(p.W, "    %s\n", p.paint(cell{"stderr: " + line, Dim}))
			}
		}
	}
}

// Ago says how long ago t was, roughly.
func Ago(now, t time.Time) string {
	d := now.Sub(t)
	switch {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return fmt.Sprintf("%dm ago", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("%dh ago", int(d.Hours()))
	}
	return fmt.Sprintf("%dd ago", int(d.Hours()/24))
}

// In says how long until t, roughly.
func In(now, t time.Time) string {
	d := t.Sub(now)
	if d < 0 {
		return "expired " + Ago(now, t)
	}
	if d < 48*time.Hour {
		return fmt.Sprintf("in %dh", int(d.Hours()))
	}
	return fmt.Sprintf("in %dd", int(d.Hours()/24))
}

// Short is the first 7 characters of a commit.
func Short(rev string) string {
	if len(rev) > 7 {
		return rev[:7]
	}
	return rev
}

func yesNo(b bool) string {
	if b {
		return "yes"
	}
	return "no"
}

func orDash(s string) string {
	if s == "" {
		return "–"
	}
	return s
}

func nonEmptyLines(s string) []string {
	var out []string
	for _, line := range strings.Split(s, "\n") {
		if strings.TrimSpace(line) != "" {
			out = append(out, line)
		}
	}
	return out
}
