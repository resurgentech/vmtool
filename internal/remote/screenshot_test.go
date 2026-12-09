package remote

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/resurgentech/vmtool/internal/app"
	"github.com/resurgentech/vmtool/pkg/vmtool"
)

func TestScreenshotClient(t *testing.T) {
	ppm := []byte("P6\n1 1\n255\n")
	var queries []string
	f := newFakeAPI(t, specVersion(t), func(w http.ResponseWriter, r *http.Request) {
		queries = append(queries, r.URL.RawQuery)
		if r.URL.Query().Get("screen") == "2" {
			w.Header().Set("Content-Type", "application/octet-stream")
			w.Header().Set("X-Screenshot-Type", "image/x-portable-pixmap")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(ppm)
			return
		}
		if r.URL.RawQuery == "" {
			w.Header().Set("X-Screenshot-Type", "image/png")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("\x89PNG"))
			return
		}
		http.Error(w, "unexpected", http.StatusBadRequest)
	})
	m := f.manager(t)
	got, err := m.Screenshot("web", 2)
	if err != nil || got.MIME != "image/x-portable-pixmap" || string(got.Data) != string(ppm) {
		t.Fatalf("screen 2: %+v %v", got, err)
	}
	got, err = m.Screenshot("web", 0)
	if err != nil || got.MIME != "image/png" || string(got.Data) != "\x89PNG" {
		t.Fatalf("screen 0: %+v %v", got, err)
	}
	if len(queries) != 2 || queries[0] != "screen=2" || queries[1] != "" {
		t.Fatalf("queries %q", queries)
	}
	paths, auths := f.seen()
	if len(paths) != 2 || paths[0] != "GET /v1/hosts/veritech01/vms/web/screenshot" {
		t.Fatalf("paths %v", paths)
	}
	for _, a := range auths {
		if a != "Bearer "+testToken {
			t.Errorf("Authorization %q", a)
		}
	}
}

func TestScreenshotClientStatuses(t *testing.T) {
	f := newFakeAPI(t, specVersion(t), func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Query().Get("screen") {
		case "1":
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusConflict)
			fmt.Fprintf(w, `{"error":"domain is not running"}`)
		case "3":
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusNotFound)
			fmt.Fprintf(w, `{"error":"no domain"}`)
		default:
			w.Header().Set("X-Screenshot-Type", "image/x-portable-pixmap")
			w.WriteHeader(http.StatusOK)
		}
	})
	m := f.manager(t)
	_, err := m.Screenshot("web", 1)
	var ae *app.Error
	if !app.AsError(err, &ae) || ae.Kind != app.KindConflict || !strings.Contains(err.Error(), "not running") {
		t.Fatalf("conflict: %v", err)
	}
	_, err = m.Screenshot("web", 3)
	if !app.AsError(err, &ae) || ae.Kind != app.KindNotFound {
		t.Fatalf("missing: %v", err)
	}
	_, err = m.Screenshot("web", 0)
	if !app.AsError(err, &ae) || ae.Kind != app.KindBadGateway || !strings.Contains(err.Error(), "empty") {
		t.Fatalf("empty: %v", err)
	}
	if _, err := m.Screenshot("web", 32); err == nil || !app.AsError(err, &ae) || ae.Kind != app.KindInvalid {
		t.Fatalf("high screen: %v", err)
	}
}

// The oversized body is one byte past the cap, so the client refuses it
// without keeping it.
func TestScreenshotClientCapsTheBody(t *testing.T) {
	f := newFakeAPI(t, specVersion(t), func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Screenshot-Type", "image/x-portable-pixmap")
		w.WriteHeader(http.StatusOK)
		buf := make([]byte, 64<<10)
		left := vmtool.ScreenshotMax + 1
		for left > 0 {
			n := len(buf)
			if n > left {
				n = left
			}
			if _, err := w.Write(buf[:n]); err != nil {
				return
			}
			left -= n
		}
	})
	_, err := f.manager(t).Screenshot("web", 0)
	var ae *app.Error
	if !app.AsError(err, &ae) || ae.Kind != app.KindBadGateway || !strings.Contains(err.Error(), "larger than") {
		t.Fatalf("cap: %v", err)
	}
}
