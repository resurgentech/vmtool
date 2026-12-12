package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/resurgentech/vmtool/internal/app"
	"github.com/resurgentech/vmtool/pkg/vmtool"
)

// plantVMLogin is the shut-off VM's folder, so save uses it and does not ask.
func plantVMLogin(t *testing.T) {
	t.Helper()
	t.Chdir(t.TempDir())
	dir := vmtool.CredsDir("veritech01", "vm1")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "password.yml"), []byte("username: bot\npassword: PLACEHOLDER-not-a-secret-7\n"), 0o600); err != nil {
		t.Fatal(err)
	}
}

// tplFake (templates_test.go) as a host that can save: VM "vm1" is shut off,
// any other is running.
func (f *tplFake) Info(name string) (*vmtool.VMInfo, error) {
	st := vmtool.StateRunning
	if name == "vm1" {
		st = vmtool.StateShutoff
	}
	return &vmtool.VMInfo{Name: name, State: st}, nil
}

func (f *tplFake) SaveTemplate(vm, name string, replace bool) (app.SavedTemplate, error) {
	r := ""
	if replace {
		r = " replace"
	}
	f.saved = append(f.saved, vm+" "+name+r)
	return app.SavedTemplate{
		TemplateInfo: app.TemplateInfo{Template: vmtool.Template{Name: name, LV: "vmtpl-000000000009", Pool: "thin-test"}},
		ExtraDisks:   []string{"vdb"},
	}, nil
}

func saveModel(t *testing.T) (model, *tplFake) {
	t.Helper()
	m, hv := templatesModel(t)
	m.vms = []vmRow{
		{Host: "veritech01", VMInfo: vmtool.VMInfo{Name: "vm1", State: vmtool.StateShutoff}},
		{Host: "veritech01", VMInfo: vmtool.VMInfo{Name: "vm2", State: vmtool.StateRunning}},
	}
	return m, hv
}

func typeText(t *testing.T, m model, s string) model {
	t.Helper()
	for _, r := range s {
		next, _ := m.Update(key(string(r)))
		m = next.(model)
	}
	return m
}

// W on a shut-off VM asks for a name; enter saves it on the VM's own host and
// the log says what was left out.
func TestSaveTemplateKeyPromptsAndSaves(t *testing.T) {
	plantVMLogin(t)
	m, hv := saveModel(t)
	next, _ := m.Update(key("W"))
	m = next.(model)
	if m.mode != modeSaveTemplate || !strings.Contains(m.View(), "veritech01/vm1") {
		t.Fatalf("W: mode %v\n%s", m.mode, m.View())
	}
	m = typeText(t, m, "proj2")
	if !strings.Contains(m.View(), "proj2") {
		t.Errorf("the typed name is not shown:\n%s", m.View())
	}
	next, cmd := m.Update(key("enter"))
	m = next.(model)
	if m.mode != modeList || cmd == nil {
		t.Fatalf("enter: mode %v cmd %v", m.mode, cmd)
	}
	msg, ok := cmd().(cmdDoneMsg)
	if !ok || msg.status != logStatusDone {
		t.Fatalf("msg = %+v", msg)
	}
	if strings.Join(hv.saved, "|") != "vm1 proj2" {
		t.Errorf("saved %v", hv.saved)
	}
	if !strings.Contains(msg.title, "proj2") || !strings.Contains(msg.title, "vdb") {
		t.Errorf("title %q does not name the template and the extra disk", msg.title)
	}
}

func TestSaveTemplateKeyReplaceAndCancel(t *testing.T) {
	plantVMLogin(t)
	m, hv := saveModel(t)
	next, _ := m.Update(key("W"))
	m = typeText(t, next.(model), "proj2")
	next, _ = m.Update(key("tab")) // toggles replace
	m = next.(model)
	if !strings.Contains(m.View(), "[x] replace") {
		t.Errorf("replace not shown:\n%s", m.View())
	}
	next, cmd := m.Update(key("enter"))
	if msg, ok := cmd().(cmdDoneMsg); !ok || msg.status != logStatusDone || strings.Join(hv.saved, "|") != "vm1 proj2 replace" {
		t.Errorf("replace: %+v %v", msg, hv.saved)
	}
	_ = next

	// esc saves nothing
	m, hv = saveModel(t)
	next, _ = m.Update(key("W"))
	m = typeText(t, next.(model), "proj2")
	next, cmd = m.Update(key("esc"))
	if next.(model).mode != modeList || cmd != nil || len(hv.saved) != 0 {
		t.Errorf("esc: mode %v cmd %v saved %v", next.(model).mode, cmd, hv.saved)
	}
}

// A VM that is not shut off is refused in the log with the fix, with no prompt
// and no host call; a bad name is refused by the shared workflow.
func TestSaveTemplateKeyRefusals(t *testing.T) {
	m, hv := saveModel(t)
	next, _ := m.Update(key("down"))
	next, cmd := next.(model).Update(key("W"))
	m = next.(model)
	if m.mode != modeList || cmd != nil || len(m.log) == 0 ||
		!strings.Contains(m.log[len(m.log)-1].title, "shut it down first: `vmtool stop veritech01/vm2`") || m.log[len(m.log)-1].status != logStatusError {
		t.Fatalf("running VM: mode %v log %+v", m.mode, m.log)
	}
	if len(hv.saved) != 0 {
		t.Errorf("saved %v", hv.saved)
	}

	m, hv = saveModel(t)
	next, _ = m.Update(key("W"))
	m = typeText(t, next.(model), "a b")
	next, cmd = m.Update(key("enter"))
	if cmd == nil {
		t.Fatal("no command")
	}
	if msg, ok := cmd().(cmdDoneMsg); !ok || msg.status != logStatusError || len(hv.saved) != 0 {
		t.Errorf("bad name: %+v saved %v", msg, hv.saved)
	}
	// an empty name is not submitted at all
	m, hv = saveModel(t)
	next, _ = m.Update(key("W"))
	next, cmd = next.(model).Update(key("enter"))
	if cmd != nil || len(hv.saved) != 0 {
		t.Errorf("empty name: cmd %v saved %v", cmd, hv.saved)
	}
}

// No VM folder: user and password, each confirmed once. A mismatch refuses
// once and does not ask the host. A match records a password-only login and
// then saves. The password is not shown.
func TestSaveTemplateCollectsALoginWhenTheVMHasNone(t *testing.T) {
	t.Chdir(t.TempDir())
	m, hv := saveModel(t)
	next, _ := m.Update(key("W"))
	m = typeText(t, next.(model), "proj2")
	next, cmd := m.Update(key("enter"))
	m = next.(model)
	if m.mode != modeSaveTemplate || cmd != nil || !strings.Contains(m.View(), "User:") {
		t.Fatalf("enter with no folder: mode %v cmd %v\n%s", m.mode, cmd, m.View())
	}
	m = typeText(t, m, "bot")
	next, _ = m.Update(key("enter"))
	m = typeText(t, next.(model), "bot2")
	next, cmd = m.Update(key("enter"))
	m = next.(model)
	if m.mode != modeList || cmd != nil || len(hv.saved) != 0 || len(m.log) == 0 ||
		!strings.Contains(m.log[len(m.log)-1].title, "username does not match") {
		t.Fatalf("user mismatch: mode %v cmd %v log %+v saved %v", m.mode, cmd, m.log, hv.saved)
	}
	if _, err := os.Stat(vmtool.ImagesDir); !os.IsNotExist(err) {
		t.Errorf(".images after a mismatch: %v", err)
	}

	m, hv = saveModel(t)
	next, _ = m.Update(key("W"))
	m = typeText(t, next.(model), "proj2")
	next, _ = m.Update(key("enter"))
	m = typeText(t, next.(model), "bot")
	next, _ = m.Update(key("enter"))
	m = typeText(t, next.(model), "bot")
	next, _ = m.Update(key("enter"))
	const pass = "PLACEHOLDER-not-a-secret-10"
	const other = "PLACEHOLDER-not-a-secret-11"
	m = typeText(t, next.(model), pass)
	if strings.Contains(m.View(), pass) || !strings.Contains(m.View(), "••••") {
		t.Fatal("the password is shown")
	}
	next, _ = m.Update(key("enter"))
	m = typeText(t, next.(model), other)
	next, cmd = m.Update(key("enter"))
	m = next.(model)
	if m.mode != modeList || cmd != nil || len(hv.saved) != 0 ||
		!strings.Contains(m.log[len(m.log)-1].title, "password does not match") ||
		strings.Contains(m.log[len(m.log)-1].title, pass) {
		t.Fatalf("password mismatch: mode %v log %+v saved %v", m.mode, m.log, hv.saved)
	}

	m, hv = saveModel(t)
	next, _ = m.Update(key("W"))
	m = typeText(t, next.(model), "proj2")
	next, _ = m.Update(key("enter"))
	m = typeText(t, next.(model), "bot")
	next, _ = m.Update(key("enter"))
	m = typeText(t, next.(model), "bot")
	next, _ = m.Update(key("enter"))
	m = typeText(t, next.(model), pass)
	next, _ = m.Update(key("enter"))
	m = typeText(t, next.(model), pass)
	next, cmd = m.Update(key("enter"))
	if cmd == nil {
		t.Fatal("no command")
	}
	msg, ok := cmd().(cmdDoneMsg)
	if !ok || msg.status != logStatusDone || strings.Join(hv.saved, "|") != "vm1 proj2" {
		t.Fatalf("save: %+v saved %v", msg, hv.saved)
	}
	got, err := vmtool.ReadImageCred("proj2")
	if err != nil || got.Username != "bot" || got.Password != pass || got.PrivateKey != "" {
		t.Error("the saved login is not the password-only record")
	}
}
