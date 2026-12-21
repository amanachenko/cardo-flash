package platform

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
)

// ServiceManager is the system's service manager registration: which manager, which scope, where
// the unit file lives and what it is called. install.sh never writes a unit itself — it calls
// `cardo-flash service install|uninstall`, so there is one implementation of this shape.
type ServiceManager struct {
	Manager  string // "systemd" | "launchd"
	Scope    string // "system" | "user"
	UnitPath string // the unit or plist file
	Label    string // systemd unit name or launchd label
}

const (
	systemdUnitName = "cardo-flash.service"
	launchdLabel    = "com.cardo-flash.server"
)

// servicePlan decides the registration from the platform and the caller: root registers a system
// service, anyone else a per-user one. Windows is deliberately absent (SPEC: non-goal).
func servicePlan() (ServiceManager, error) {
	euid := os.Geteuid()
	home, err := os.UserHomeDir()
	if err != nil {
		return ServiceManager{}, fmt.Errorf("home directory: %w", err)
	}
	switch runtime.GOOS {
	case "linux":
		if euid == 0 {
			return ServiceManager{"systemd", "system", "/etc/systemd/system/" + systemdUnitName, systemdUnitName}, nil
		}
		return ServiceManager{"systemd", "user", filepath.Join(home, ".config/systemd/user/"+systemdUnitName), systemdUnitName}, nil
	case "darwin":
		if euid == 0 {
			return ServiceManager{"launchd", "system", "/Library/LaunchDaemons/" + launchdLabel + ".plist", launchdLabel}, nil
		}
		return ServiceManager{"launchd", "user", filepath.Join(home, "Library/LaunchAgents/"+launchdLabel+".plist"), launchdLabel}, nil
	default:
		return ServiceManager{}, fmt.Errorf("no service manager on %s", runtime.GOOS)
	}
}

// ServiceInstall writes the unit for this binary and starts it. execPath is the installed binary
// (os.Executable at call time); the unit runs `serve --data-dir <dir>`, and bind, port and the
// token come from config.json — one source of truth, not two.
func ServiceInstall(execPath, dataDir string) (ServiceManager, error) {
	mgr, err := servicePlan()
	if err != nil {
		return ServiceManager{}, err
	}
	var body string
	switch mgr.Manager {
	case "systemd":
		body = renderSystemdUnit(execPath, dataDir, mgr.Scope)
	case "launchd":
		body = renderLaunchdPlist(execPath, dataDir, mgr.Label)
	}
	if err := os.MkdirAll(filepath.Dir(mgr.UnitPath), 0o755); err != nil {
		return ServiceManager{}, fmt.Errorf("create unit dir: %w", err)
	}
	if err := os.WriteFile(mgr.UnitPath, []byte(body), 0o644); err != nil {
		return ServiceManager{}, fmt.Errorf("write %s: %w", mgr.UnitPath, err)
	}
	switch mgr.Manager {
	case "systemd":
		if err := mgr.systemctl("daemon-reload"); err != nil {
			return mgr, err
		}
		if err := mgr.systemctl("enable", "--now", mgr.Label); err != nil {
			return mgr, fmt.Errorf("start %s: %w", mgr.Label, err)
		}
	case "launchd":
		// Reinstalling over a loaded job needs a bootout first, and launchd tears the job down
		// asynchronously: bootstrap immediately after can fail with EIO (5) and leave the service
		// stopped. Wait for the job to actually be gone, then bootstrap with one retry.
		if err := mgr.launchctl("print", mgr.jobTarget()); err == nil {
			_ = mgr.launchctl("bootout", mgr.jobTarget())
			mgr.waitJobGone(5 * time.Second)
		}
		var startErr error
		for attempt := 0; attempt < 3; attempt++ {
			if startErr = mgr.launchctl("bootstrap", mgr.domain(), mgr.UnitPath); startErr == nil {
				break
			}
			time.Sleep(300 * time.Millisecond)
		}
		if startErr != nil {
			return mgr, fmt.Errorf("start %s: %w", mgr.Label, startErr)
		}
	}
	return mgr, nil
}

// waitJobGone polls launchctl until the job is unloaded or the timeout passes.
func (m ServiceManager) waitJobGone(timeout time.Duration) {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if err := m.launchctl("print", m.jobTarget()); err != nil {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// ServiceUninstall stops the job and removes the unit file. Stopping something that is not loaded
// is not an error: uninstall must be idempotent. What must not survive is the unit file.
func ServiceUninstall() (ServiceManager, error) {
	mgr, err := servicePlan()
	if err != nil {
		return ServiceManager{}, err
	}
	switch mgr.Manager {
	case "systemd":
		// disable --now fails on a unit that is already gone; that is the state we want.
		_ = mgr.systemctl("disable", "--now", mgr.Label)
	case "launchd":
		_ = mgr.launchctl("bootout", mgr.jobTarget())
	}
	if err := os.Remove(mgr.UnitPath); err != nil && !os.IsNotExist(err) {
		return mgr, fmt.Errorf("remove %s: %w", mgr.UnitPath, err)
	}
	if mgr.Manager == "systemd" {
		_ = mgr.systemctl("daemon-reload")
	}
	return mgr, nil
}

func (m ServiceManager) systemctl(args ...string) error {
	if m.Scope == "user" {
		args = append([]string{"--user"}, args...)
	}
	return run("systemctl", args...)
}

func (m ServiceManager) launchctl(args ...string) error {
	return run("launchctl", args...)
}

// domain and jobTarget are the launchd handles: a root job lives in system, a user job in the
// gui session of that uid.
func (m ServiceManager) domain() string {
	if m.Scope == "system" {
		return "system"
	}
	return "gui/" + strconv.Itoa(os.Getuid())
}

func (m ServiceManager) jobTarget() string {
	return m.domain() + "/" + m.Label
}

func run(name string, args ...string) error {
	out, err := exec.Command(name, args...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("%s %s: %v: %s", name, strings.Join(args, " "), err, strings.TrimSpace(string(out)))
	}
	return nil
}

// renderSystemdUnit is pure so the unit is testable without a service manager. Paths with spaces
// are quoted; a quote inside a path is escaped the way systemd parses ExecStart.
//
// A system unit runs as root, so it is sandboxed: it cannot gain privileges, sees the system and
// the home directories read-only, has its own /tmp, and may write only its data directory. A
// user unit runs as that user already, and most of these settings need a system manager.
func renderSystemdUnit(execPath, dataDir, scope string) string {
	wantedBy := "multi-user.target"
	hardening := `NoNewPrivileges=yes
PrivateTmp=yes
ProtectSystem=strict
ProtectHome=read-only
ReadWritePaths=` + systemdQuote(dataDir) + `
ProtectKernelTunables=yes
ProtectKernelModules=yes
ProtectControlGroups=yes
RestrictSUIDSGID=yes
LockPersonality=yes
UMask=0077
`
	if scope == "user" {
		wantedBy, hardening = "default.target", ""
	}
	return `[Unit]
Description=cardo-flash - one binary, one SQLite file, one page
After=network.target

[Service]
ExecStart=` + systemdQuote(execPath) + ` serve --data-dir ` + systemdQuote(dataDir) + `
Restart=on-failure
RestartSec=2
` + hardening + `
[Install]
WantedBy=` + wantedBy + "\n"
}

func systemdQuote(s string) string {
	s = strings.ReplaceAll(s, `\`, `\\`)
	s = strings.ReplaceAll(s, `"`, `\"`)
	return `"` + s + `"`
}

// renderLaunchdPlist is pure; XML escaping keeps a path with spaces, ampersands or angle brackets
// loadable. ProgramArguments carries the arguments as array elements, so a space inside a path is
// never a word break.
func renderLaunchdPlist(execPath, dataDir, label string) string {
	logPath := filepath.Join(dataDir, "service.log")
	return `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>Label</key>
	<string>` + xmlEscape(label) + `</string>
	<key>ProgramArguments</key>
	<array>
		<string>` + xmlEscape(execPath) + `</string>
		<string>serve</string>
		<string>--data-dir</string>
		<string>` + xmlEscape(dataDir) + `</string>
	</array>
	<key>RunAtLoad</key>
	<true/>
	<key>KeepAlive</key>
	<true/>
	<key>StandardOutPath</key>
	<string>` + xmlEscape(logPath) + `</string>
	<key>StandardErrorPath</key>
	<string>` + xmlEscape(logPath) + `</string>
</dict>
</plist>
`
}

func xmlEscape(s string) string {
	s = strings.ReplaceAll(s, "&", "&amp;")
	s = strings.ReplaceAll(s, "<", "&lt;")
	s = strings.ReplaceAll(s, ">", "&gt;")
	s = strings.ReplaceAll(s, `"`, "&quot;")
	return strings.ReplaceAll(s, "'", "&apos;")
}
