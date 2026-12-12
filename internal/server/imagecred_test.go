package server

import (
	"errors"
	"net/http"
	"os"
	"strings"
	"testing"

	"github.com/resurgentech/vmtool/internal/app"
	"github.com/resurgentech/vmtool/internal/config"
	"github.com/resurgentech/vmtool/internal/hosts"
	"github.com/resurgentech/vmtool/pkg/vmtool"
)

func TestPutImageCredential(t *testing.T) {
	t.Chdir(t.TempDir())
	opened := 0
	res := hosts.NewWith("box", config.RoleWorkstation, nil, func() (app.Manager, func(), error) {
		opened++
		return nil, func() {}, errors.New("libvirt")
	})
	h := handlerFor(&handlers{hosts: res, role: config.RoleWorkstation})
	const pass = "PLACEHOLDER-not-a-secret-10"

	// An empty body is refused by the decoder before the handler runs.
	if rec := do(h, http.MethodPut, "/v1/images/ubuntu2404/credential", ""); rec.Code != 400 {
		t.Fatalf("missing body: %d %s", rec.Code, rec.Body)
	}
	if rec := do(h, http.MethodPut, "/v1/images/ubuntu2404/credential", `{}`); rec.Code != 400 || !strings.Contains(rec.Body.String(), "username") {
		t.Fatalf("empty object: %d %s", rec.Code, rec.Body)
	}
	if rec := do(h, http.MethodPut, "/v1/images/ubuntu2404/credential", `{"username":"","password":"`+pass+`"}`); rec.Code != 400 || !strings.Contains(rec.Body.String(), "username") || strings.Contains(rec.Body.String(), pass) {
		t.Fatalf("empty username: %d %s", rec.Code, rec.Body)
	}
	if rec := do(h, http.MethodPut, "/v1/images/ubuntu2404/credential", `{"username":"bot","password":""}`); rec.Code != 400 || !strings.Contains(rec.Body.String(), "password") {
		t.Fatalf("empty password: %d %s", rec.Code, rec.Body)
	}
	if rec := do(h, http.MethodPut, "/v1/images/ubuntu2404/credential", `{"username":"bot","password":"`+pass+`","private_key":"PLACEHOLDER-not-a-secret-11"}`); rec.Code != 400 || !strings.Contains(rec.Body.String(), "private_key") || strings.Contains(rec.Body.String(), pass) {
		t.Fatalf("one key: %d %s", rec.Code, rec.Body)
	}
	if rec := do(h, http.MethodPut, "/v1/images/.hidden/credential", `{"username":"bot","password":"`+pass+`"}`); rec.Code != 400 {
		t.Fatalf("bad name: %d %s", rec.Code, rec.Body)
	}
	if _, err := os.Stat(vmtool.ImagesDir); !os.IsNotExist(err) {
		t.Fatalf(".images exists after refusals: %v", err)
	}

	rec := do(h, http.MethodPut, "/v1/images/ubuntu2404/credential", `{"username":"bot","password":"`+pass+`"}`)
	if rec.Code != 204 || strings.Contains(rec.Body.String(), pass) || rec.Body.Len() != 0 {
		t.Fatalf("put: %d %s", rec.Code, rec.Body)
	}
	got, err := vmtool.ReadImageCred("ubuntu2404")
	if err != nil || got.Username != "bot" || got.Password != pass || got.PrivateKey != "" || got.PublicKey != "" {
		t.Error("the record was not the password-only login")
	}
	if opened != 0 {
		t.Errorf("libvirt opened %d times", opened)
	}
}
