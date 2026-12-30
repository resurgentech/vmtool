package app

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/resurgentech/vmtool/pkg/vmtool"
)

// gfVMs is a create's host whose Reboot, or whose Info after the reboot, can
// be made to fail.
type gfVMs struct {
	nwVMs
	rebootErr error
	infoErr   error // Info's error once Reboot was called
}

func (f *gfVMs) Reboot(string) error { f.rec("Reboot"); return f.rebootErr }
func (f *gfVMs) Info(name string) (*vmtool.VMInfo, error) {
	if f.infoErr != nil && f.has("Reboot") {
		return nil, f.infoErr
	}
	return f.nwVMs.Info(name)
}

// gfCreate runs a create with --disk-size on hv1/web whose grow fails, and
// the playbook pb ("" for none). hook, when not nil, sees every event first.
func gfCreate(t *testing.T, m *gfVMs, pb string, hook func(ProgressEvent)) nwRun {
	t.Helper()
	svc := &Service{}
	fakeSSHTime(svc)
	m.ip = "10.0.0.5"
	t.Chdir(t.TempDir())
	r := nwRun{log: sshStub(t)}
	in := CreateVMInput{Host: "hv1", Name: "web", Image: "u.qcow2", DiskSizeGB: 20, Playbook: pb}
	plantCreateLogin(t, in.Image, in.SSHUser, in.SSHPass)
	in.OnProgress = func(ev ProgressEvent) {
		if hook != nil {
			hook(ev)
		}
		r.evs = append(r.evs, ev)
	}
	r.info, r.err = svc.WithTunnel(appTunnel()).CreateVM(t.Context(), m, in)
	return r
}

func failGrow(t *testing.T) {
	t.Helper()
	t.Setenv("STUB_GROW_FAIL", "1")
	t.Setenv("STUB_GROW_OUT", "growpart: grow boom")
}

func wantInError(t *testing.T, err error, wants ...string) {
	t.Helper()
	for _, want := range wants {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error lacks %q: %v", want, err)
		}
	}
}

// wantGrowEvent checks that the failed grow was still emitted, output and all.
func wantGrowEvent(t *testing.T, evs []ProgressEvent) {
	t.Helper()
	if ev, ok := lastEvent(evs, "grow_disk"); !ok || ev.Status != "error" || !strings.Contains(ev.Output, "grow boom") {
		t.Errorf("last grow_disk event = %+v, want the error with its output", ev)
	}
}

// A failed grow does not skip the playbook (rotate_bot.yml replaces an
// image's public logins) nor its reboot; create still ends in an error.
func TestCreateGrowFailureStillRunsPlaybook(t *testing.T) {
	failGrow(t)
	m := &gfVMs{}
	r := gfCreate(t, m, playbookFile(t), nil)
	if r.err == nil {
		t.Fatal("expected an error")
	}
	if n := len(callsWith(r.log, "grow")); n != 1 {
		t.Errorf("grow ran %d times, want 1", n)
	}
	if n := len(callsWith(r.log, "other ")); n != 1 {
		t.Errorf("the playbook ran %d times, want 1", n)
	}
	if !m.has("Reboot") {
		t.Error("no reboot")
	}
	if got := stageSeq(r.evs); !strings.HasSuffix(got, "wait_ssh,grow_disk,playbook,reboot") {
		t.Errorf("stages = %s", got)
	}
	for _, stage := range []string{"playbook", "reboot"} {
		if ev, _ := lastEvent(r.evs, stage); ev.Status != "done" {
			t.Errorf("last %s event = %+v, want done", stage, ev)
		}
	}
	wantGrowEvent(t, r.evs)
	if r.info == nil || r.info.Name != "web" {
		t.Errorf("info = %+v, want the VM", r.info)
	}
	ae := asAppErr(t, r.err)
	if ae.Kind != KindInternal || ae.Op != "grow_disk" || !strings.Contains(ae.Output, "grow boom") {
		t.Errorf("kind %v op %q output %q", ae.Kind, ae.Op, ae.Output)
	}
	var ee *exec.ExitError
	if !errors.As(r.err, &ee) {
		t.Errorf("the original error is not wrapped: %#v", r.err)
	}
	wantInError(t, r.err, "hv1/web exists and is running", "disk was not grown", "p.yml ran", "rebooted", "growing disk:")
}

func TestCreateGrowFailureWithoutPlaybook(t *testing.T) {
	failGrow(t)
	m := &gfVMs{}
	r := gfCreate(t, m, "", nil)
	if r.err == nil {
		t.Fatal("expected an error")
	}
	if m.has("Reboot") || len(callsWith(r.log, "other ")) != 0 {
		t.Errorf("a playbook or a reboot without being asked: %v %q", m.calls, callsWith(r.log, ""))
	}
	wantGrowEvent(t, r.evs)
	if r.info == nil {
		t.Error("no VM info with the error")
	}
	ae := asAppErr(t, r.err)
	if ae.Kind != KindInternal || ae.Op != "grow_disk" || !strings.Contains(ae.Output, "grow boom") {
		t.Errorf("kind %v op %q output %q", ae.Kind, ae.Op, ae.Output)
	}
	wantInError(t, r.err, "hv1/web exists and is running", "disk was not grown", "no playbook was asked for", "growing disk:")
}

// Neither failure hides the other: both messages and both outputs.
func TestCreateGrowAndPlaybookFail(t *testing.T) {
	failGrow(t)
	t.Setenv("STUB_OTHER_FAIL", "1")
	t.Setenv("STUB_OTHER_OUT", "PLAY boom")
	m := &gfVMs{}
	r := gfCreate(t, m, playbookFile(t), nil)
	if r.err == nil {
		t.Fatal("expected an error")
	}
	if m.has("Reboot") {
		t.Error("rebooted after a failed playbook")
	}
	wantGrowEvent(t, r.evs)
	if r.info == nil {
		t.Error("no VM info with the error")
	}
	ae := asAppErr(t, r.err)
	if ae.Kind != KindInternal || ae.Op != "playbook" {
		t.Errorf("kind %v op %q", ae.Kind, ae.Op)
	}
	if !strings.Contains(ae.Output, "grow boom") || !strings.Contains(ae.Output, "PLAY boom") {
		t.Errorf("output %q lacks one of the two", ae.Output)
	}
	wantInError(t, r.err, "running playbook p.yml", "disk of hv1/web was not grown", "growing disk:")
}

// A bad playbook name is found only here. The VM exists by then, so with the
// failed grow it is an internal error that carries the VM, not a 400.
func TestCreateGrowFailsAndPlaybookNameIsBad(t *testing.T) {
	failGrow(t)
	r := gfCreate(t, &gfVMs{}, "noext", nil)
	if r.err == nil {
		t.Fatal("expected an error")
	}
	if ae := asAppErr(t, r.err); ae.Kind != KindInternal || ae.Op != "playbook" || r.info == nil {
		t.Errorf("kind %v op %q info %+v", ae.Kind, ae.Op, r.info)
	}
	wantInError(t, r.err, "must end in .yml", "was not grown", "growing disk:")
}

func TestCreateGrowAndRebootFail(t *testing.T) {
	boom := errors.New("reboot boom")
	for name, m := range map[string]*gfVMs{
		"request":    {rebootErr: boom},
		"info after": {infoErr: boom},
	} {
		t.Run(name, func(t *testing.T) {
			failGrow(t)
			r := gfCreate(t, m, playbookFile(t), nil)
			if r.err == nil {
				t.Fatal("expected an error")
			}
			var ee *exec.ExitError
			if !errors.Is(r.err, boom) || !errors.As(r.err, &ee) {
				t.Errorf("one of the two errors is not wrapped: %v", r.err)
			}
			wantInError(t, r.err, "reboot boom", "was not grown", "growing disk:")
		})
	}
	t.Run("never back", func(t *testing.T) {
		failGrow(t)
		answers(t, "STUB_BOOT_ANSWERS", bootOld, "down")
		r := gfCreate(t, &gfVMs{}, playbookFile(t), nil)
		if r.err == nil {
			t.Fatal("expected an error")
		}
		if ae := asAppErr(t, r.err); ae.Op != "reboot" || !strings.Contains(ae.Output, "grow boom") {
			t.Errorf("op %q output %q", ae.Op, ae.Output)
		}
		wantInError(t, r.err, "did not come back from its reboot", "playbook succeeded", "was not grown", "growing disk:")
	})
}

// The grow's temporary inventory cannot be made: the same as a failed grow.
func TestCreateGrowInventoryFailureStillRunsPlaybook(t *testing.T) {
	tmp, gone := os.TempDir(), filepath.Join(t.TempDir(), "gone")
	m := &gfVMs{}
	r := gfCreate(t, m, playbookFile(t), func(ev ProgressEvent) {
		if ev.Stage != "grow_disk" {
			return
		}
		if ev.Status == "start" {
			t.Setenv("TMPDIR", gone)
		} else {
			t.Setenv("TMPDIR", tmp)
		}
	})
	if r.err == nil {
		t.Fatal("expected an error")
	}
	if len(callsWith(r.log, "grow")) != 0 || len(callsWith(r.log, "other ")) != 1 || !m.has("Reboot") {
		t.Errorf("calls %q, host %v: want no grow, one playbook, a reboot", callsWith(r.log, ""), m.calls)
	}
	if ae := asAppErr(t, r.err); ae.Kind != KindInternal || ae.Op != "grow_disk" {
		t.Errorf("kind %v op %q", ae.Kind, ae.Op)
	}
	if !errors.Is(r.err, os.ErrNotExist) {
		t.Errorf("the original error is not wrapped: %v", r.err)
	}
	wantInError(t, r.err, "disk was not grown", "p.yml ran")
}
