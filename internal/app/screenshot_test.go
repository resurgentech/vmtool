package app

import (
	"context"
	"strings"
	"testing"

	"github.com/resurgentech/vmtool/pkg/vmtool"
	"libvirt.org/go/libvirt"
)

type shotFake struct {
	Manager
	name   string
	screen uint
	shot   vmtool.Screenshot
	err    error
}

func (s *shotFake) Screenshot(name string, screen uint) (vmtool.Screenshot, error) {
	s.name, s.screen = name, screen
	return s.shot, s.err
}

// unwrapOnly has no Screenshot of its own. AsShooter has to walk to the inner
// Manager, the way a pool wrapper does.
type unwrapOnly struct {
	Manager
	inner Manager
}

func (u unwrapOnly) Unwrap() Manager { return u.inner }

func TestScreenshotFindsAWrappedShooter(t *testing.T) {
	inner := &shotFake{shot: vmtool.Screenshot{MIME: "image/x-portable-pixmap", Data: []byte("P6")}}
	got, err := (&Service{}).Screenshot(context.Background(), unwrapOnly{inner: inner}, "web", 0)
	if err != nil || inner.name != "web" || inner.screen != 0 || string(got.Data) != "P6" || got.MIME != "image/x-portable-pixmap" {
		t.Fatalf("got %+v err %v call %s/%d", got, err, inner.name, inner.screen)
	}
}

func TestScreenshotNoShooter(t *testing.T) {
	_, err := (&Service{}).Screenshot(context.Background(), unwrapOnly{}, "web", 0)
	var ae *Error
	if !AsError(err, &ae) || ae.Kind != KindInternal || !strings.Contains(err.Error(), "does not serve screenshots") {
		t.Fatalf("err %v", err)
	}
}

func TestScreenshotMapsLibvirtErrors(t *testing.T) {
	shut := &shotFake{err: libvirt.Error{Code: libvirt.ERR_OPERATION_INVALID, Message: "domain is not running"}}
	_, err := (&Service{}).Screenshot(context.Background(), shut, "web", 0)
	var ae *Error
	if !AsError(err, &ae) || ae.Kind != KindConflict || !strings.Contains(err.Error(), "not running") {
		t.Fatalf("shut off: %v", err)
	}

	missing := &shotFake{err: libvirt.Error{Code: libvirt.ERR_NO_DOMAIN, Message: "no domain"}}
	_, err = (&Service{}).Screenshot(context.Background(), missing, "web", 0)
	if !AsError(err, &ae) || ae.Kind != KindNotFound {
		t.Fatalf("missing: %v", err)
	}
}

func TestScreenshotRejectsAHighScreen(t *testing.T) {
	inner := &shotFake{}
	_, err := (&Service{}).Screenshot(context.Background(), inner, "web", 32)
	var ae *Error
	if !AsError(err, &ae) || ae.Kind != KindInvalid || inner.name != "" {
		t.Fatalf("err %v, called %q", err, inner.name)
	}
}
