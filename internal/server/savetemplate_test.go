package server

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/resurgentech/vmtool/internal/api"
	"github.com/resurgentech/vmtool/internal/app"
	"github.com/resurgentech/vmtool/internal/config"
	"github.com/resurgentech/vmtool/internal/hosts"
	"github.com/resurgentech/vmtool/internal/storeclient"
	"github.com/resurgentech/vmtool/pkg/vmtool"
)

// SaveTemplate makes tmplMgr an app.TemplateSaver. The fake records the call
// and answers a fixed saved template (or err).
func (f *tmplMgr) SaveTemplate(vm, name string, replace bool) (app.SavedTemplate, error) {
	if f.onSave != nil {
		f.onSave()
	}
	f.rec("SaveTemplate %s %s %v", vm, name, replace)
	if f.err != nil {
		return app.SavedTemplate{}, f.err
	}
	return app.SavedTemplate{
		TemplateInfo: tplInfo("vmtpl-000000000009", name, vmtool.TemplateOriginSaved, false),
		ExtraDisks:   []string{"vdb"},
	}, nil
}

func saveRoutes(t *testing.T) (http.Handler, *tmplMgr) {
	h, m := templateRoutes(t)
	m.info.State = vmtool.StateShutoff
	return h, m
}

func TestSaveTemplateRoute(t *testing.T) {
	h, m := saveRoutes(t)
	rec := do(h, "POST", "/v1/hosts/box/templates", `{"from_vm":"vm1","name":"proj2","replace":true}`)
	if rec.Code != 201 {
		t.Fatalf("save: %d %s", rec.Code, rec.Body)
	}
	var got api.TemplateInfo
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.Name != "proj2" || got.Origin != api.TemplateInfoOrigin("saved") || got.Lv != "vmtpl-000000000009" ||
		got.ExtraDisks == nil || len(*got.ExtraDisks) != 1 || (*got.ExtraDisks)[0] != "vdb" {
		t.Errorf("answer %+v", got)
	}
	if g := strings.Join(m.got(), "|"); g != "Info vm1|SaveTemplate vm1 proj2 true" {
		t.Errorf("calls %q", g)
	}
	// the other routes never carry extra_disks
	if rec := do(h, "GET", "/v1/hosts/box/templates", ""); strings.Contains(rec.Body.String(), "extra_disks") {
		t.Errorf("list carries extra_disks: %s", rec.Body)
	}
}

func TestSaveTemplateRouteStatuses(t *testing.T) {
	h, m := saveRoutes(t)
	body := `{"from_vm":"vm1","name":"proj2"}`
	for _, tc := range []struct {
		name string
		err  error
		code int
	}{
		{"name in use", &app.Error{Kind: app.KindConflict, Err: errors.New("name in use; --replace")}, 409},
		{"no room", &app.Error{Kind: app.KindConflict, Err: vmtool.ErrThinNoRoom}, 409},
		{"not on a thin pool", &app.Error{Kind: app.KindInvalid, Err: errors.New("templates are saved from VMs on a thin pool")}, 400},
		{"vm not found", fmt.Errorf("domain: %w", vmtool.ErrNotFound), 404},
		{"helper failed", errors.New("helper exploded"), 500},
	} {
		m.err = tc.err
		if rec := do(h, "POST", "/v1/hosts/box/templates", body); rec.Code != tc.code {
			t.Errorf("%s: %d %s, want %d", tc.name, rec.Code, rec.Body, tc.code)
		}
	}
	// a VM that is not shut off is a 409 naming the fix; the host is not asked
	m.err = nil
	m.info.State = vmtool.StateRunning
	m.reset()
	rec := do(h, "POST", "/v1/hosts/box/templates", body)
	if rec.Code != 409 || !strings.Contains(rec.Body.String(), "shut it down first") {
		t.Errorf("running: %d %s", rec.Code, rec.Body)
	}
	for _, c := range m.got() {
		if strings.HasPrefix(c, "SaveTemplate") {
			t.Errorf("the host was asked to save a running VM: %q", m.got())
		}
	}
}

func TestSaveTemplateRouteBadInput(t *testing.T) {
	h, m := saveRoutes(t)
	for name, body := range map[string]string{
		"image and from_vm":  `{"image":"img1","from_vm":"vm1","name":"proj"}`,
		"neither":            `{"name":"proj"}`,
		"no name":            `{"from_vm":"vm1"}`,
		"empty name":         `{"from_vm":"vm1","name":""}`,
		"path as name":       `{"from_vm":"vm1","name":"../x"}`,
		"bad vm":             `{"from_vm":"a b","name":"proj"}`,
		"name without vm":    `{"image":"img1","name":"proj"}`,
		"replace with image": `{"image":"img1","replace":true}`,
		"pool with from_vm":  `{"from_vm":"vm1","name":"proj","pool":"thin-test"}`,
	} {
		if rec := do(h, "POST", "/v1/hosts/box/templates", body); rec.Code != 400 {
			t.Errorf("%s: %d %s, want 400", name, rec.Code, rec.Body)
		}
	}
	if g := m.got(); len(g) != 0 {
		t.Errorf("the host was asked for bad input: %q", g)
	}
}

// A save moves no image, so it never decides the store mode (no probe of the
// store), while building an image template does.
func TestSaveTemplateDoesNotProbeTheStore(t *testing.T) {
	s := newSrvStore(t)
	m := &tmplMgr{rtMgr: newRTMgr(t)}
	m.info.State = vmtool.StateShutoff
	t.Chdir(t.TempDir())
	res := hosts.NewWith("box", config.RoleHypervisor, nil, func() (app.Manager, func(), error) { return m, func() {}, nil })
	pool := s.ts.Client().Transport.(*http.Transport).TLSClientConfig.RootCAs
	h := handlerFor(&handlers{hosts: res, role: config.RoleHypervisor, storeURL: s.ts.URL,
		storeToken: func() (string, error) { return srvStoreTok, nil }, storeOpts: []storeclient.Option{storeclient.WithRootCAs(pool)}})

	if rec := do(h, "POST", "/v1/hosts/box/templates", `{"from_vm":"vm1","name":"proj2"}`); rec.Code != 201 {
		t.Fatalf("save: %d %s", rec.Code, rec.Body)
	}
	if n := s.whoami.Load(); n != 0 {
		t.Errorf("a save probed the store %d times", n)
	}
	if rec := do(h, "POST", "/v1/hosts/box/templates", `{"image":"img1"}`); rec.Code == 0 {
		t.Fatal("no answer")
	}
	if n := s.whoami.Load(); n != 1 {
		t.Errorf("an image template request probed the store %d times, want 1 (the control)", n)
	}
}

// A workstation forwards a save for a listed host to the daemon, with the
// caller's bearer, and the extra-disks list comes back.
func TestWorkstationForwardsSaveTemplate(t *testing.T) {
	t.Chdir(t.TempDir())
	const callerToken = "test-caller-token-91b7"
	m := &tmplMgr{rtMgr: newRTMgr(t)}
	m.info.State = vmtool.StateShutoff
	hv, pool, hvLog := hypervisor(t, m, callerToken)
	ws := workstation(t, hv.URL, pool, callerToken, &handlers{})
	body := `{"from_vm":"vm1","name":"proj2","replace":true}`
	t.Setenv("VMTOOL_SSH_USER", "bot")
	t.Setenv("VMTOOL_SSH_PASSWORD", "PLACEHOLDER-not-a-secret-10")
	r := httptest.NewRequest("POST", "/v1/hosts/veritech01/templates", strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Authorization", "Bearer "+callerToken)
	rec := httptest.NewRecorder()
	ws.ServeHTTP(rec, r)
	if rec.Code != 400 || !strings.Contains(rec.Body.String(), "no image credential supplied") {
		t.Fatalf("missing login: %d %s", rec.Code, rec.Body)
	}
	if strings.Contains(strings.Join(m.got(), "|"), "SaveTemplate") {
		t.Errorf("daemon was asked to save with no login: %q", m.got())
	}
	m.reset()
	dir := vmtool.CredsDir("veritech01", "vm1")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "password.yml"), []byte("username: bot\npassword: PLACEHOLDER-not-a-secret-7\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	r = httptest.NewRequest("POST", "/v1/hosts/veritech01/templates", strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Authorization", "Bearer "+callerToken)
	rec = httptest.NewRecorder()
	ws.ServeHTTP(rec, r)
	if rec.Code != 201 || !strings.Contains(rec.Body.String(), `"extra_disks":["vdb"]`) {
		t.Fatalf("save: %d %s", rec.Code, rec.Body)
	}
	if got := strings.Join(m.got(), "|"); !strings.Contains(got, "SaveTemplate vm1 proj2 true") {
		t.Errorf("daemon calls %q", got)
	}
	for _, s := range hvLog.seen() {
		if !strings.HasSuffix(s, " Bearer "+callerToken) {
			t.Errorf("daemon saw %q, want the caller's bearer", s)
		}
	}
}

// A workstation save: the VM folder and a credential object are two sources
// (400, no volume, no .images). The object alone is recorded before the host
// is asked, and the daemon's request does not carry it. The server's
// environment is not a source.
func TestWorkstationSaveCredentialRules(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("VMTOOL_SSH_USER", "bot")
	t.Setenv("VMTOOL_SSH_PASSWORD", "PLACEHOLDER-not-a-secret-10")
	const callerToken = "test-caller-token-91b7"
	const pass = "PLACEHOLDER-not-a-secret-10"
	m := &tmplMgr{rtMgr: newRTMgr(t)}
	m.info.State = vmtool.StateShutoff
	m.onSave = func() {
		if _, err := os.Stat(filepath.Join(vmtool.ImagesDir, "proj2", "password.yml")); err != nil {
			t.Errorf("login was not recorded before the host was asked: %v", err)
		}
	}
	hv, pool, hvLog := hypervisor(t, m, callerToken)
	hvLog.captureBody = true
	ws := workstation(t, hv.URL, pool, callerToken, &handlers{})
	post := func(body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("POST", "/v1/hosts/veritech01/templates", strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Authorization", "Bearer "+callerToken)
		rec := httptest.NewRecorder()
		ws.ServeHTTP(rec, r)
		return rec
	}
	cred := `{"from_vm":"vm1","name":"proj2","credential":{"username":"bot","password":"` + pass + `"}}`

	dir := vmtool.CredsDir("veritech01", "vm1")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "password.yml"), []byte("username: bot\npassword: PLACEHOLDER-not-a-secret-7\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	rec := post(cred)
	if rec.Code != 400 || !strings.Contains(rec.Body.String(), "is the login") || strings.Contains(rec.Body.String(), pass) {
		t.Fatalf("two sources: %d %s", rec.Code, rec.Body)
	}
	if strings.Contains(strings.Join(m.got(), "|"), "SaveTemplate") {
		t.Errorf("host was asked to save: %q", m.got())
	}
	if _, err := os.Stat(vmtool.ImagesDir); !os.IsNotExist(err) {
		t.Errorf(".images exists after two sources: %v", err)
	}

	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	m.reset()
	rec = post(cred)
	if rec.Code != 201 || strings.Contains(rec.Body.String(), pass) {
		t.Fatalf("credential only: %d %s", rec.Code, rec.Body)
	}
	got, err := vmtool.ReadImageCred("proj2")
	if err != nil || got.Username != "bot" || got.Password != pass || got.PrivateKey != "" {
		t.Error("the image login was not the password-only record")
	}
	if !strings.Contains(strings.Join(m.got(), "|"), "SaveTemplate vm1 proj2 false") {
		t.Errorf("daemon calls %q", m.got())
	}
	for _, b := range hvLog.seenBodies() {
		if strings.Contains(b, pass) || strings.Contains(b, "credential") {
			t.Error("the daemon was sent the credential")
		}
	}

	m.reset()
	if err := os.RemoveAll(vmtool.ImagesDir); err != nil {
		t.Fatal(err)
	}
	half := `{"from_vm":"vm1","name":"proj2","credential":{"username":"bot","password":"` + pass + `","private_key":"PLACEHOLDER-not-a-secret-11"}}`
	rec = post(half)
	if rec.Code != 400 || !strings.Contains(rec.Body.String(), "private_key") || strings.Contains(rec.Body.String(), pass) || strings.Contains(rec.Body.String(), "PLACEHOLDER-not-a-secret-11") {
		t.Fatalf("half pair: %d %s", rec.Code, rec.Body)
	}
	if len(m.got()) != 0 {
		t.Errorf("host was asked for a bad credential: %q", m.got())
	}
	if _, err := os.Stat(vmtool.ImagesDir); !os.IsNotExist(err) {
		t.Errorf(".images exists after a half pair: %v", err)
	}
}

// The daemon saves the disk and ignores a credential object: it does not log
// it and it does not write .images.
func TestDaemonIgnoresSaveCredential(t *testing.T) {
	h, m := saveRoutes(t)
	var logs bytes.Buffer
	defer captureLogs(&logs)()
	const pass = "PLACEHOLDER-not-a-secret-10"
	body := `{"from_vm":"vm1","name":"proj2","credential":{"username":"bot","password":"` + pass + `"}}`
	rec := do(h, "POST", "/v1/hosts/box/templates", body)
	if rec.Code != 201 {
		t.Fatalf("save: %d %s", rec.Code, rec.Body)
	}
	if strings.Contains(logs.String(), pass) || strings.Contains(rec.Body.String(), pass) {
		t.Error("the password reached a log or the response")
	}
	if _, err := os.Stat(vmtool.ImagesDir); !os.IsNotExist(err) {
		t.Errorf("daemon wrote .images: %v", err)
	}
	if !strings.Contains(strings.Join(m.got(), "|"), "SaveTemplate vm1 proj2 false") {
		t.Errorf("calls %q", m.got())
	}
}

// A workstation prepare with no recorded login is 400 before the host builds.
func TestWorkstationPrepareRequiresTheImageLogin(t *testing.T) {
	t.Chdir(t.TempDir())
	m := &tmplMgr{rtMgr: newRTMgr(t)}
	res := hosts.NewWith("box", config.RoleWorkstation, nil, func() (app.Manager, func(), error) {
		return m, func() {}, nil
	})
	h := handlerFor(&handlers{hosts: res, role: config.RoleWorkstation})
	rec := do(h, "POST", "/v1/hosts/box/templates", `{"image":"img1"}`)
	if rec.Code != 400 || !strings.Contains(rec.Body.String(), "prepare_template:") || !strings.Contains(rec.Body.String(), "img1") || !strings.Contains(rec.Body.String(), "has no credential") {
		t.Fatalf("prepare: %d %s", rec.Code, rec.Body)
	}
	if strings.Contains(strings.Join(m.got(), "|"), "PrepareTemplate") {
		t.Errorf("host was asked: %q", m.got())
	}
}
