package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/resurgentech/vmtool/internal/app"
	"github.com/resurgentech/vmtool/internal/config"
	"github.com/resurgentech/vmtool/internal/hosts"
	"github.com/resurgentech/vmtool/pkg/vmtool"
)

// shotHost is one host whose only real method is Screenshot.
type shotHost struct {
	app.Manager
	mime   string
	data   []byte
	err    error
	name   string
	screen uint
	calls  int
}

func (s *shotHost) Screenshot(name string, screen uint) (vmtool.Screenshot, error) {
	s.calls++
	s.name, s.screen = name, screen
	if s.err != nil {
		return vmtool.Screenshot{}, s.err
	}
	return vmtool.Screenshot{MIME: s.mime, Data: append([]byte(nil), s.data...)}, nil
}

func installShotHost(t *testing.T, h *shotHost) {
	t.Helper()
	old := newResolver
	t.Cleanup(func() { newResolver = old })
	newResolver = func(e *env) *hosts.Resolver {
		return hosts.NewWith(e.cfg.Name, config.RoleWorkstation, nil, func() (app.Manager, func(), error) {
			return h, func() {}, nil
		})
	}
}

func TestScreenshotCommandWritesTheFile(t *testing.T) {
	t.Setenv(config.TokenEnv, gateToken)
	dir := writeWorkdir(t, "name: jetfire\n"+goodConfig(), "")
	t.Chdir(dir)
	host := &shotHost{mime: "image/x-portable-pixmap", data: []byte("P6\n# x\n1 1\n255\n")}
	installShotHost(t, host)

	var out, errb bytes.Buffer
	root, _ := rootFor(dir, &out, &errb)
	root.SetArgs([]string{"screenshot", "jetfire/web", "--screen", "0"})
	if err := root.Execute(); err != nil {
		t.Fatal(err)
	}
	if host.calls != 1 || host.name != "web" || host.screen != 0 {
		t.Fatalf("call name %q screen %d calls %d", host.name, host.screen, host.calls)
	}
	got, err := os.ReadFile(filepath.Join(dir, "web.ppm"))
	if err != nil || !bytes.Equal(got, host.data) {
		t.Fatalf("file %q %v", got, err)
	}
	if out.String() != "web.ppm\nimage/x-portable-pixmap\n" || errb.Len() != 0 {
		t.Fatalf("stdout %q stderr %q", out.String(), errb.String())
	}

	out.Reset()
	root, _ = rootFor(dir, &out, &errb)
	root.SetArgs([]string{"screenshot", "jetfire/web", "shot.ppm"})
	if err := root.Execute(); err != nil {
		t.Fatal(err)
	}
	got, err = os.ReadFile(filepath.Join(dir, "shot.ppm"))
	if err != nil || !bytes.Equal(got, host.data) || !strings.HasPrefix(out.String(), "shot.ppm\n") {
		t.Fatalf("named file %q out %q err %v", got, out.String(), err)
	}
}

func TestScreenshotCommandNamesAPng(t *testing.T) {
	t.Setenv(config.TokenEnv, gateToken)
	dir := writeWorkdir(t, "name: jetfire\n"+goodConfig(), "")
	t.Chdir(dir)
	installShotHost(t, &shotHost{mime: "image/png", data: []byte("\x89PNG")})
	var out, errb bytes.Buffer
	root, _ := rootFor(dir, &out, &errb)
	root.SetArgs([]string{"screenshot", "jetfire/web"})
	if err := root.Execute(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "web.png")); err != nil {
		t.Fatal(err)
	}
}

func TestScreenshotCommandWithoutAShooter(t *testing.T) {
	t.Setenv(config.TokenEnv, gateToken)
	dir := writeWorkdir(t, "name: jetfire\n"+goodConfig(), "")
	f := installFakeHosts(t)
	var out, errb bytes.Buffer
	root, _ := rootFor(dir, &out, &errb)
	root.SetArgs([]string{"screenshot", "jetfire/web"})
	err := root.Execute()
	if err == nil || !strings.Contains(err.Error(), "does not serve screenshots") {
		t.Fatalf("err %v", err)
	}
	if ops, _ := f.seen(); len(ops) != 0 {
		t.Fatalf("ops %v", ops)
	}
}
