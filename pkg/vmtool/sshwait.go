package vmtool

import (
	"bytes"
	"errors"
	"fmt"
	"os/exec"
	"regexp"
	"strings"
	"time"
)

// SSHProbeInterval is the pause between two failed SSH probes.
const SSHProbeInterval = time.Second

// sshProbeConnectTimeout is ssh's ConnectTimeout for one probe, in seconds.
const sshProbeConnectTimeout = "2"

// SSHClock is the time source of WaitSSH. The zero value is the wall clock;
// tests set both fields to run a wait on a fake one.
type SSHClock struct {
	Now   func() time.Time
	Sleep func(time.Duration)
}

func (c SSHClock) now() time.Time {
	if c.Now != nil {
		return c.Now()
	}
	return time.Now()
}

func (c SSHClock) sleep(d time.Duration) {
	if c.Sleep != nil {
		c.Sleep(d)
		return
	}
	time.Sleep(d)
}

// ProbeSSH builds one `ssh ... true` to VM name on host through the tunnel,
// with exactly auth (not the credentials fallback vmSSH applies) and the
// same host-key options as the inventory. It exits 0 only when the login and
// the remote true succeed. A password login goes through `sshpass -e` with
// the password in SSHPASS, never in argv.
//
// BatchMode=yes (no prompt) is set for a key login only: OpenSSH's BatchMode
// also turns password authentication off, so a password login instead gets
// NumberOfPasswordPrompts=1, which makes a wrong password fail at once.
func ProbeSSH(t Tunnel, host, name string, auth Auth) (*exec.Cmd, error) {
	return probeCmd(t, host, name, auth, "true")
}

// probeCmd is ProbeSSH running remote instead of true.
func probeCmd(t Tunnel, host, name string, auth Auth, remote ...string) (*exec.Cmd, error) {
	if err := validVMKey(host, name); err != nil {
		return nil, err
	}
	if err := t.check(); err != nil {
		return nil, err
	}
	opts := []string{
		"-o", "ProxyCommand=" + t.ProxyCommand(host, name),
		"-o", "ConnectTimeout=" + sshProbeConnectTimeout,
	}
	if auth.KeyPath == "" && auth.Password != "" {
		opts = append(opts, "-o", "NumberOfPasswordPrompts=1")
	} else {
		opts = append(opts, "-o", "BatchMode=yes")
	}
	cmd := buildSSH(host+"/"+name, true, auth, opts, remote)
	cmd.Env = t.Environ(cmd.Environ())
	return cmd, nil
}

// WaitSSH blocks until a login to VM name on host through the tunnel works
// (ProbeSSH), retrying every SSHProbeInterval for at most timeout. It
// returns the last attempt's combined output, on failure too.
func WaitSSH(t Tunnel, host, name string, auth Auth, timeout time.Duration, clk SSHClock) (string, error) {
	deadline := clk.now().Add(timeout)
	for {
		cmd, err := ProbeSSH(t, host, name, auth)
		if err != nil {
			return "", fmt.Errorf("waiting for SSH: %w", err)
		}
		out, err := cmd.CombinedOutput()
		if err == nil {
			return string(out), nil
		}
		if cmd.Err != nil { // refused to start (a missing tool)
			return string(out), fmt.Errorf("waiting for SSH: %w", err)
		}
		if !clk.now().Add(SSHProbeInterval).Before(deadline) {
			return string(out), fmt.Errorf("waiting for SSH: %w", err)
		}
		clk.sleep(SSHProbeInterval)
	}
}

// BootIDPath is the guest file whose content is new at every boot.
const BootIDPath = "/proc/sys/kernel/random/boot_id"

var bootIDRe = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

// errNotStarted marks a probe that could not start (a missing tool), which no
// retry fixes.
var errNotStarted = errors.New("the probe could not start")

// ReadBootID logs in to VM name on host once, with ProbeSSH's options, and
// returns the guest's boot id (BootIDPath). It fails when the login fails,
// the file cannot be read, or what it holds is not a boot id; out is what
// the attempt printed (stderr, then the unexpected stdout).
func ReadBootID(t Tunnel, host, name string, auth Auth) (id, out string, err error) {
	cmd, err := probeCmd(t, host, name, auth, "cat", BootIDPath)
	if err != nil {
		return "", "", err
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		if cmd.Err != nil {
			return "", stderr.String(), fmt.Errorf("%w: %w", errNotStarted, err)
		}
		return "", stderr.String(), err
	}
	id = strings.TrimSpace(stdout.String())
	if !bootIDRe.MatchString(id) {
		return "", stderr.String() + stdout.String(), fmt.Errorf("%s did not hold a boot id", BootIDPath)
	}
	return id, stderr.String(), nil
}

// WaitNewBoot blocks until VM name on host is back from a reboot, retrying
// every SSHProbeInterval for at most timeout, and returns the last attempt's
// output. With old (the boot id read before the reboot) it waits for a login
// that answers a different boot id: one that still answers old is a guest
// not yet down. With old empty (the id could not be read) it waits for a
// probe (ProbeSSH) to fail at least once and then for one to work.
func WaitNewBoot(t Tunnel, host, name string, auth Auth, old string, timeout time.Duration, clk SSHClock) (string, error) {
	deadline := clk.now().Add(timeout)
	down := false
	for {
		var out string
		var err error
		if old != "" {
			var id string
			id, out, err = ReadBootID(t, host, name, auth)
			if err == nil && id == old {
				err = fmt.Errorf("the guest still answers boot id %s: it has not gone down yet", old)
			}
			if errors.Is(err, errNotStarted) {
				return out, fmt.Errorf("waiting for the reboot: %w", err)
			}
		} else {
			cmd, cerr := ProbeSSH(t, host, name, auth)
			if cerr != nil {
				return "", fmt.Errorf("waiting for the reboot: %w", cerr)
			}
			b, rerr := cmd.CombinedOutput()
			out = string(b)
			switch {
			case rerr != nil && cmd.Err != nil:
				return out, fmt.Errorf("waiting for the reboot: %w", rerr)
			case rerr != nil:
				down = true
				err = rerr
			case !down:
				err = errors.New("SSH has not dropped yet: the guest is not down")
			}
		}
		if err == nil {
			return out, nil
		}
		if !clk.now().Add(SSHProbeInterval).Before(deadline) {
			return out, fmt.Errorf("waiting for the reboot: %w", err)
		}
		clk.sleep(SSHProbeInterval)
	}
}
