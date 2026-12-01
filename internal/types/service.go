package types

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/nxtw/fleetreeve/internal/core"
)

func init() { core.Register(serviceType{}) }

type serviceType struct{}

func (serviceType) Name() string { return "service" }
func (serviceType) Doc() string {
	return "Manages a service's running state and boot-time enablement (systemd, OpenRC or SysV). Restarts when notified."
}

func (serviceType) Schema() core.Schema {
	return core.Schema{
		"name":     {Kind: core.String, NameVar: true, Doc: "Service name (defaults to the title)."},
		"ensure":   {Kind: core.String, Enum: []string{"running", "stopped"}, Doc: "Desired running state; unmanaged when omitted."},
		"enabled":  {Kind: core.Bool, Doc: "Start at boot; unmanaged when omitted."},
		"reload":   {Kind: core.Bool, Doc: "Reload instead of restart when notified."},
		"provider": {Kind: core.String, Enum: []string{"systemd", "openrc", "sysv"}, Doc: "Init system; detected when omitted."},
	}
}

type svc struct {
	ctx            *core.Ctx
	provider, name string
}

func (serviceType) svc(ctx *core.Ctx, r *core.Resource) (*svc, error) {
	p := r.Str("provider")
	if p == "" {
		if _, err := os.Stat("/run/systemd/system"); err == nil && ctx.Has("systemctl") {
			p = "systemd"
		} else if ctx.Has("rc-service") {
			p = "openrc"
		} else if ctx.Has("service") {
			p = "sysv"
		} else {
			return nil, fmt.Errorf("no supported init system found on this host (systemd, openrc, sysv)")
		}
	}
	return &svc{ctx, p, r.Str("name")}, nil
}

func (s *svc) running() bool {
	switch s.provider {
	case "systemd":
		return s.ctx.Cmd("systemctl", "is-active", "--quiet", s.name).OK()
	case "openrc":
		return s.ctx.Cmd("rc-service", s.name, "status").OK()
	}
	return s.ctx.Cmd("service", s.name, "status").OK()
}

func (s *svc) enabled() bool {
	switch s.provider {
	case "systemd":
		return s.ctx.Cmd("systemctl", "is-enabled", "--quiet", s.name).OK()
	case "openrc":
		out := s.ctx.Cmd("rc-update", "show", "default").Stdout
		return regexp.MustCompile(`(?m)^\s*` + regexp.QuoteMeta(s.name) + `\s*\|`).MatchString(out)
	}
	m, _ := filepath.Glob("/etc/rc[2345].d/S??" + s.name)
	return len(m) > 0
}

func (s *svc) action(a string) error {
	var res core.CmdResult
	switch s.provider {
	case "systemd":
		res = s.ctx.Cmd("systemctl", a, s.name)
	case "openrc":
		res = s.ctx.Cmd("rc-service", s.name, a)
	default:
		res = s.ctx.Cmd("service", s.name, a)
	}
	if !res.OK() {
		return res.Error(a)
	}
	return nil
}

func (s *svc) enable(on bool) error {
	var res core.CmdResult
	switch s.provider {
	case "systemd":
		res = s.ctx.Cmd("systemctl", map[bool]string{true: "enable", false: "disable"}[on], s.name)
	case "openrc":
		res = s.ctx.Cmd("rc-update", map[bool]string{true: "add", false: "del"}[on], s.name, "default")
	default:
		if s.ctx.Has("update-rc.d") {
			res = s.ctx.Cmd("update-rc.d", s.name, map[bool]string{true: "enable", false: "disable"}[on])
		} else {
			res = s.ctx.Cmd("chkconfig", s.name, map[bool]string{true: "on", false: "off"}[on])
		}
	}
	if !res.OK() {
		return res.Error("enable")
	}
	return nil
}

func (t serviceType) Check(ctx *core.Ctx, r *core.Resource) ([]core.Change, error) {
	s, err := t.svc(ctx, r)
	if err != nil {
		return nil, err
	}
	var changes []core.Change
	if want := r.Str("ensure"); want != "" {
		cur := "stopped"
		if s.running() {
			cur = "running"
		}
		if cur != want {
			changes = append(changes, core.Change{Prop: "ensure", From: cur, To: want})
		}
	}
	if r.Has("enabled") {
		if cur, want := s.enabled(), r.Bool("enabled"); cur != want {
			changes = append(changes, core.Change{Prop: "enabled", From: strconv.FormatBool(cur), To: strconv.FormatBool(want)})
		}
	}
	return changes, nil
}

func (t serviceType) Apply(ctx *core.Ctx, r *core.Resource, changes []core.Change) error {
	s, err := t.svc(ctx, r)
	if err != nil {
		return err
	}
	for _, c := range changes {
		switch c.Prop {
		case "enabled":
			err = s.enable(r.Bool("enabled"))
		case "ensure":
			err = s.action(map[string]string{"running": "start", "stopped": "stop"}[c.To])
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// Snapshot records whether the service runs and starts at boot.
func (t serviceType) Snapshot(ctx *core.Ctx, r *core.Resource) (core.Snapshot, error) {
	s, err := t.svc(ctx, r)
	if err != nil {
		return nil, err
	}
	return core.Snapshot{"running": s.running(), "enabled": s.enabled()}, nil
}

func (t serviceType) Restore(ctx *core.Ctx, r *core.Resource, snap core.Snapshot) error {
	s, err := t.svc(ctx, r)
	if err != nil {
		return err
	}
	if want, ok := snap["enabled"].(bool); ok && want != s.enabled() {
		if err := s.enable(want); err != nil {
			return err
		}
	}
	if want, ok := snap["running"].(bool); ok && want != s.running() {
		return s.action(map[bool]string{true: "start", false: "stop"}[want])
	}
	return nil
}

func (t serviceType) Refresh(ctx *core.Ctx, r *core.Resource, applied []core.Change) (bool, error) {
	for _, c := range applied {
		if c.Prop == "ensure" {
			return false, nil // just started or stopped; nothing to restart
		}
	}
	s, err := t.svc(ctx, r)
	if err != nil {
		return false, err
	}
	if r.Str("ensure") == "stopped" || !s.running() {
		return false, nil
	}
	if r.Bool("reload") {
		return true, s.action("reload")
	}
	return true, s.action("restart")
}

// Brought: fleetreeve set the service going - it found it stopped and not
// enabled, and started and enabled it - or the service's own unit is a
// file fleetreeve created, or comes from a package fleetreeve installed. A
// service that was there and in use before is not fleetreeve's to stop.
func (serviceType) Brought(ctx *core.Ctx, r *core.Resource, changes []core.Change, ever bool, created func(string) bool) bool {
	started, enabled := false, false
	for _, c := range changes {
		started = started || (c.Prop == "ensure" && c.From == "stopped" && c.To == "running")
		enabled = enabled || (c.Prop == "enabled" && c.From == "false" && c.To == "true")
	}
	if started && enabled {
		return true
	}
	name := r.Str("name")
	for _, unit := range []string{"/etc/systemd/system/" + name + ".service", "/etc/systemd/system/" + name, "/etc/init.d/" + name} {
		if created("file[" + unit + "]") {
			return true
		}
	}
	// A host that fleetreeve set up before it kept track of this: the
	// service is one fleetreeve changed, and its unit came with a package
	// that fleetreeve installed.
	if !ever || ctx == nil {
		return false
	}
	for _, unit := range []string{"/usr/lib/systemd/system/" + name + ".service", "/lib/systemd/system/" + name + ".service", "/etc/init.d/" + name} {
		if _, err := os.Lstat(unit); err != nil {
			continue
		}
		pkg := ""
		if ctx.Has("rpm") {
			if res := ctx.Cmd("rpm", "-qf", "--qf", "%{NAME}\\n", unit); res.OK() {
				pkg = strings.TrimSpace(strings.SplitN(res.Stdout, "\n", 2)[0])
			}
		}
		if pkg == "" && ctx.Has("dpkg") {
			if res := ctx.Cmd("dpkg", "-S", unit); res.OK() {
				pkg = strings.TrimSpace(strings.SplitN(strings.SplitN(res.Stdout, ":", 2)[0], ",", 2)[0])
			}
		}
		if pkg != "" && created("package["+pkg+"]") {
			return true
		}
	}
	return false
}

// Absent stops the service and takes it out of the boot.
func (serviceType) Absent(r *core.Resource) map[string]any {
	a := map[string]any{"name": r.Str("name"), "ensure": "stopped", "enabled": false}
	if p := r.Str("provider"); p != "" {
		a["provider"] = p
	}
	return a
}

// Leaving says, for `fleetreeve types`, what happens to a resource that
// leaves the manifest.
func (serviceType) Leaving() string {
	return "A service that fleetreeve set going is stopped and taken out of the boot: one it found stopped and not enabled, or whose unit fleetreeve created or installed. One that was in use already is left."
}
