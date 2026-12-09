package server

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/resurgentech/vmtool/internal/app"
	"github.com/resurgentech/vmtool/pkg/vmtool"
	"libvirt.org/go/libvirt"
)

// shotMgr is a host that answers Screenshot and records the call. A wrapper
// around it has no Screenshot of its own, so the route has to unwrap.
type shotMgr struct {
	app.Manager
	shot   vmtool.Screenshot
	err    error
	calls  int
	screen uint
	name   string
}

func (s *shotMgr) Screenshot(name string, screen uint) (vmtool.Screenshot, error) {
	s.calls++
	s.name, s.screen = name, screen
	return s.shot, s.err
}

type shotWrap struct {
	app.Manager
	inner app.Manager
}

func (w shotWrap) Unwrap() app.Manager { return w.inner }

func TestScreenshotRoute(t *testing.T) {
	m := &shotMgr{shot: vmtool.Screenshot{MIME: "image/x-portable-pixmap", Data: []byte("P6\n1 1\n255\n")}}
	h := thinServer(t, shotWrap{inner: m})

	rec := do(h, "GET", "/v1/hosts/box/vms/web/screenshot", "")
	if rec.Code != 200 || rec.Body.String() != string(m.shot.Data) ||
		rec.Header().Get("Content-Type") != "application/octet-stream" ||
		rec.Header().Get("X-Screenshot-Type") != "image/x-portable-pixmap" ||
		rec.Header().Get("Content-Length") != fmt.Sprint(len(m.shot.Data)) {
		t.Fatalf("screenshot: %d %q type %q len %q", rec.Code, rec.Body.String(), rec.Header().Get("X-Screenshot-Type"), rec.Header().Get("Content-Length"))
	}
	if m.calls != 1 || m.name != "web" || m.screen != 0 {
		t.Fatalf("call %s screen %d calls %d", m.name, m.screen, m.calls)
	}

	rec = do(h, "GET", "/v1/hosts/box/vms/web/screenshot?screen=2", "")
	if rec.Code != 200 || m.screen != 2 {
		t.Fatalf("screen 2: %d call %d", rec.Code, m.screen)
	}

	calls := m.calls
	rec = do(h, "GET", "/v1/hosts/box/vms/web/screenshot?screen=-1", "")
	if rec.Code != 400 || !strings.Contains(rec.Body.String(), "screen") || m.calls != calls {
		t.Fatalf("negative: %d %s calls %d", rec.Code, rec.Body, m.calls)
	}

	m.err = libvirt.Error{Code: libvirt.ERR_OPERATION_INVALID, Message: "domain is not running"}
	rec = do(h, "GET", "/v1/hosts/box/vms/web/screenshot", "")
	if rec.Code != 409 || !strings.Contains(rec.Body.String(), "not running") {
		t.Fatalf("shut off: %d %s", rec.Code, rec.Body)
	}

	m.err = fmt.Errorf("looking up domain: %w", vmtool.ErrNotFound)
	rec = do(h, "GET", "/v1/hosts/box/vms/web/screenshot", "")
	if rec.Code != 404 {
		t.Fatalf("missing: %d %s", rec.Code, rec.Body)
	}
}

func TestScreenshotRouteUnknownHost(t *testing.T) {
	h := thinServer(t, &shotMgr{})
	rec := do(h, http.MethodGet, "/v1/hosts/nope/vms/web/screenshot", "")
	if rec.Code != 404 || !strings.Contains(rec.Body.String(), "nope") {
		t.Fatalf("unknown host: %d %s", rec.Code, rec.Body)
	}
}
