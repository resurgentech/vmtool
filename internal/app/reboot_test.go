package app

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/resurgentech/vmtool/pkg/vmtool"
)

const (
	bootOld = "11111111-1111-4111-8111-111111111111"
	bootNew = "22222222-2222-4222-8222-222222222222"
)

// rbVMs is a create's host whose Info reports an address that changes with
// every boot id read the stub ssh has answered (10.0.0.<10+n>), so a test can
// tell when the returned info was read.
type rbVMs struct {
	nwVMs
	log string
}

func (f *rbVMs) Info(name string) (*vmtool.VMInfo, error) {
	ip := fmt.Sprintf("10.0.0.%d", 10+len(callsWith(f.log, "bootid ")))
	return &vmtool.VMInfo{Name: name, IP: ip, State: vmtool.StateRunning}, nil
}

func callsWith(log, prefix string) []string {
	b, _ := os.ReadFile(log)
	var out []string
	for _, l := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		if strings.HasPrefix(l, prefix) {
			out = append(out, l)
		}
	}
	return out
}

func answers(t *testing.T, env string, lines ...string) {
	t.Helper()
	p := filepath.Join(t.TempDir(), env)
	if err := os.WriteFile(p, []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv(env, p)
}

func playbookFile(t *testing.T) string {
	t.Helper()
	pb := filepath.Join(t.TempDir(), "p.yml")
	if err := os.WriteFile(pb, []byte("- hosts: all\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return pb
}

// rbCreate runs a playbook create (or a plain one, pb "") against an rbVMs
// with the stub tools and a fake clock; the clock never sleeps for real.
func rbCreate(t *testing.T, svc *Service, pb string) (*rbVMs, nwRun) {
	t.Helper()
	fakeSSHTime(svc)
	m := &rbVMs{nwVMs: nwVMs{createVMs: createVMs{ip: "10.0.0.5"}}}
	t.Chdir(t.TempDir())
	r := nwRun{log: sshStub(t)}
	m.log = r.log
	in := CreateVMInput{Host: "jetfire", Name: "web", Image: "u.qcow2", Playbook: pb}
	plantCreateLogin(t, in.Image, in.SSHUser, in.SSHPass)
	in.OnProgress = func(ev ProgressEvent) { r.evs = append(r.evs, ev) }
	r.info, r.err = svc.WithTunnel(appTunnel()).CreateVM(t.Context(), m, in)
	return m, r
}

func lastEvent(evs []ProgressEvent, stage string) (ProgressEvent, bool) {
	for i := len(evs) - 1; i >= 0; i-- {
		if evs[i].Stage == stage {
			return evs[i], true
		}
	}
	return ProgressEvent{}, false
}

// The guest answers its old boot id three times after the reboot (it is not
// down yet), then refuses, then answers a new one: create returns after the
// new id, not before, and its info is read after that.
func TestCreatePlaybookWaitsForNewBoot(t *testing.T) {
	answers(t, "STUB_BOOT_ANSWERS", bootOld, bootOld, bootOld, bootOld, "down", bootNew)
	m, r := rbCreate(t, &Service{}, playbookFile(t))
	if r.err != nil {
		t.Fatal(r.err)
	}
	if !m.has("Reboot") {
		t.Fatal("no reboot")
	}
	if n := len(callsWith(r.log, "bootid ")); n != 6 {
		t.Fatalf("%d boot id reads, want 6 (one before the reboot, five after): %q", n, callsWith(r.log, ""))
	}
	if r.info == nil || r.info.IP != "10.0.0.16" {
		t.Errorf("info = %+v, want the one read after the new boot (10.0.0.16)", r.info)
	}
	ev, ok := lastEvent(r.evs, "reboot")
	if !ok || ev.Status != "done" {
		t.Fatalf("last reboot event = %+v", ev)
	}
	if got := stageSeq(r.evs); !strings.HasSuffix(got, "playbook,reboot") {
		t.Errorf("stages = %s, want ... playbook,reboot", got)
	}
	// the reads went over the playbook's login, through the tunnel
	for _, c := range callsWith(r.log, "bootid ") {
		if !strings.Contains(c, "jetfire/web") || !strings.Contains(c, "/proc/sys/kernel/random/boot_id") {
			t.Errorf("read = %q", c)
		}
	}
}

// A guest that never comes back, or never goes down: the wait_ssh-style
// error naming the VM and the timeout, the VM left as it is.
func TestCreatePlaybookRebootTimeout(t *testing.T) {
	for name, after := range map[string]string{"never back": "down", "never down": bootOld} {
		t.Run(name, func(t *testing.T) {
			answers(t, "STUB_BOOT_ANSWERS", bootOld, after)
			m, r := rbCreate(t, &Service{SSHTimeout: 30 * time.Second}, playbookFile(t))
			if r.err == nil {
				t.Fatal("expected an error")
			}
			for _, want := range []string{"jetfire/web", "30s", "reboot", "exists and is running", "playbook succeeded"} {
				if !strings.Contains(r.err.Error(), want) {
					t.Errorf("error lacks %q: %v", want, r.err)
				}
			}
			var ae *Error
			if !AsError(r.err, &ae) || ae.Kind != KindInternal {
				t.Errorf("error = %#v, want an internal *Error", r.err)
			}
			if m.has("Destroy") || m.has("Delete") {
				t.Errorf("the VM was removed: %v", m.calls)
			}
			if r.info == nil {
				t.Error("no VM info with the error")
			}
			if ev, ok := lastEvent(r.evs, "reboot"); !ok || ev.Status != "error" {
				t.Errorf("last reboot event = %+v", ev)
			}
		})
	}
}

// No boot id before the reboot: wait for SSH to fail at least once, then to
// answer.
func TestCreatePlaybookRebootFallbackWithoutBootID(t *testing.T) {
	answers(t, "STUB_BOOT_ANSWERS", "nofile")
	// the create's own wait, then after the reboot: still up, down, down, up
	answers(t, "STUB_PROBE_ANSWERS", "ok", "ok", "down", "down", "ok")
	_, r := rbCreate(t, &Service{}, playbookFile(t))
	if r.err != nil {
		t.Fatal(r.err)
	}
	if n := len(callsWith(r.log, "probe ")); n != 5 {
		t.Fatalf("%d probes, want 5 (the create's wait, then up, down, down, up): %q", n, callsWith(r.log, ""))
	}
	if n := len(callsWith(r.log, "bootid ")); n != 1 {
		t.Errorf("%d boot id reads, want 1 (before the reboot only)", n)
	}
	var start ProgressEvent
	for _, ev := range r.evs {
		if ev.Stage == "reboot" && ev.Status == "start" {
			start = ev
		}
	}
	if !strings.Contains(start.Detail, "boot id") {
		t.Errorf("reboot start = %q, want it to say the boot id could not be read", start.Detail)
	}
	if ev, ok := lastEvent(r.evs, "reboot"); !ok || ev.Status != "done" {
		t.Errorf("last reboot event = %+v", ev)
	}
}

// Without --playbook: no reboot, no boot id read, one SSH wait.
func TestCreateWithoutPlaybookHasNoRebootWait(t *testing.T) {
	m, r := rbCreate(t, &Service{}, "")
	if r.err != nil {
		t.Fatal(r.err)
	}
	if m.has("Reboot") {
		t.Error("rebooted without a playbook")
	}
	if n := len(callsWith(r.log, "bootid ")); n != 0 {
		t.Errorf("%d boot id reads", n)
	}
	if n := len(callsWith(r.log, "probe ")); n != 1 {
		t.Errorf("%d probes, want 1", n)
	}
	if _, ok := lastEvent(r.evs, "reboot"); ok {
		t.Error("a reboot stage without a playbook")
	}
}
