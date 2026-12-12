package store

import (
	"encoding/json"
	"strings"
	"testing"
)

const (
	phImgPass = "PLACEHOLDER-not-a-secret-4"
	phImgKey  = "PLACEHOLDER-KEY-not-a-key"
	phImgPub  = "PLACEHOLDER-PUBKEY-not-a-key"
	phImgUser = "PLACEHOLDER-user"
)

func imgCredBody(pass string, keys map[string]string) string {
	m := map[string]string{"username": phImgUser, "password": pass}
	for k, v := range keys {
		m[k] = v
	}
	b, _ := json.Marshal(m)
	return string(b)
}

func TestImageCredentialRoundTrip(t *testing.T) {
	e := newEnv(t)
	bare := "/v1/credentials/images/ubuntu2404"
	spelling := "/v1/credentials/images/ubuntu2404.qcow2"
	body := imgCredBody(phImgPass, nil)

	code, b := e.cred(t, "GET", bare, "")
	if code != 404 || strings.Contains(string(b), phImgPass) {
		t.Fatalf("get before any record = %d %s", code, b)
	}
	code, b = e.cred(t, "PUT", bare, body)
	if code != 404 || strings.Contains(string(b), phImgPass) || strings.Contains(string(b), phImgUser) {
		t.Fatalf("put with no image = %d %s", code, b)
	}

	raw := []byte("PLACEHOLDER-image-bytes")
	resp, b := e.push(t, "ubuntu2404", raw, sum(raw))
	if resp.StatusCode != 201 {
		t.Fatalf("push = %d %s", resp.StatusCode, b)
	}
	resp, b = e.push(t, "ubuntu2404", raw, sum(raw))
	if resp.StatusCode != 200 {
		t.Fatalf("same digest = %d %s", resp.StatusCode, b)
	}
	if keys := e.blob.Keys(); len(keys) != 1 {
		t.Fatalf("same digest stored %d objects: %v", len(keys), keys)
	}
	code, b = e.cred(t, "GET", spelling, "")
	if code != 404 || strings.Contains(string(b), phImgPass) {
		t.Fatalf("push does not create a credential, get = %d %s", code, b)
	}

	code, b = e.cred(t, "PUT", spelling, body)
	if code != 200 {
		t.Fatalf("put = %d %s", code, b)
	}
	m := decode(t, b)
	for _, f := range []string{"password", "private_key", "public_key", "username"} {
		if _, ok := m[f]; ok {
			t.Errorf("PUT response has %s", f)
		}
	}
	if m["name"] != "ubuntu2404" || m["updated"] == nil || len(m) != 2 {
		t.Errorf("put body %v", m)
	}
	if strings.Contains(string(b), phImgPass) {
		t.Errorf("PUT echoes the password: %s", b)
	}

	checkGet := func(path string) {
		t.Helper()
		code, b := e.cred(t, "GET", path, "")
		if code != 200 {
			t.Fatalf("get %s = %d %s", path, code, b)
		}
		got := decode(t, b)
		want := map[string]string{
			"name": "ubuntu2404", "username": phImgUser, "password": phImgPass,
			"private_key": "", "public_key": "",
		}
		for k, v := range want {
			if got[k] != v {
				t.Errorf("%s %s = %v", path, k, got[k])
			}
		}
		if got["updated"] == nil {
			t.Errorf("%s has no updated", path)
		}
	}
	checkGet(bare)
	checkGet(spelling)

	replaced := imgCredBody("PLACEHOLDER-not-a-secret-5", map[string]string{"private_key": phImgKey, "public_key": phImgPub})
	code, b = e.cred(t, "PUT", bare, replaced)
	if code != 200 || strings.Contains(string(b), phImgKey) || strings.Contains(string(b), "PLACEHOLDER-not-a-secret-5") {
		t.Fatalf("replace = %d %s", code, b)
	}
	code, b = e.cred(t, "GET", spelling, "")
	if code != 200 {
		t.Fatalf("get after replace = %d %s", code, b)
	}
	got := decode(t, b)
	if got["password"] != "PLACEHOLDER-not-a-secret-5" || got["private_key"] != phImgKey || got["public_key"] != phImgPub || got["name"] != "ubuntu2404" {
		t.Fatalf("replaced record %v", got)
	}

	if code, _ = e.cred(t, "DELETE", spelling, ""); code != 204 {
		t.Fatalf("delete = %d", code)
	}
	code, b = e.cred(t, "GET", bare, "")
	if code != 404 || strings.Contains(string(b), "PLACEHOLDER-not-a-secret-5") || strings.Contains(string(b), phImgKey) {
		t.Fatalf("get after delete = %d %s", code, b)
	}
	if code, _ = e.cred(t, "DELETE", bare, ""); code != 404 {
		t.Fatalf("second delete = %d", code)
	}
	resp, b = e.call(t, "GET", "/v1/images/ubuntu2404", "Bearer "+tokA, nil, nil)
	if resp.StatusCode != 200 {
		t.Fatalf("credential delete removed the image: %d %s", resp.StatusCode, b)
	}
	logs := e.logs.String()
	for _, secret := range []string{phImgPass, phImgKey, phImgPub, "PLACEHOLDER-not-a-secret-5", tokA} {
		if strings.Contains(logs, secret) {
			t.Errorf("log contains %q", secret)
		}
	}
}

func TestImageCredentialHalfPairWritesNothing(t *testing.T) {
	e := newEnv(t)
	e.mustPush(t, "ubuntu2404.qcow2", []byte("PLACEHOLDER-image-bytes"))
	path := "/v1/credentials/images/ubuntu2404"
	put := func(body string) (int, string) {
		t.Helper()
		code, b := e.cred(t, "PUT", path, body)
		return code, string(b)
	}
	onlyPriv, _ := json.Marshal(map[string]string{"username": phImgUser, "password": phImgPass, "private_key": phImgKey})
	onlyPub, _ := json.Marshal(map[string]string{"username": phImgUser, "password": phImgPass, "public_key": phImgPub})
	cases := []struct {
		name, body, field string
	}{
		{"private key only", string(onlyPriv), "public_key"},
		{"public key only", string(onlyPub), "private_key"},
		{"empty username", `{"username":"","password":"` + phImgPass + `"}`, "username"},
		{"empty password", `{"username":"` + phImgUser + `","password":""}`, "password"},
		{"missing password", `{"username":"` + phImgUser + `"}`, "password"},
	}
	for _, c := range cases {
		code, b := put(c.body)
		if code != 400 || !strings.Contains(b, c.field) {
			t.Errorf("%s = %d %s, want 400 naming %s", c.name, code, b, c.field)
		}
		for _, secret := range []string{phImgPass, phImgKey, phImgPub} {
			if strings.Contains(b, secret) {
				t.Errorf("%s echoes %q", c.name, secret)
			}
		}
	}
	if code, b := e.cred(t, "GET", path, ""); code != 404 || strings.Contains(string(b), phImgPass) {
		t.Fatalf("a rejected PUT stored a record: %d %s", code, b)
	}

	ok := imgCredBody(phImgPass, map[string]string{"private_key": phImgKey, "public_key": phImgPub})
	if code, b := put(ok); code != 200 {
		t.Fatalf("pair = %d %s", code, b)
	}
	code, b := put(string(onlyPriv))
	if code != 400 || !strings.Contains(b, "public_key") || strings.Contains(b, phImgKey) {
		t.Fatalf("half pair after a record = %d %s", code, b)
	}
	code, got := e.cred(t, "GET", "/v1/credentials/images/ubuntu2404.qcow2", "")
	if code != 200 {
		t.Fatalf("get after rejected replace = %d %s", code, got)
	}
	m := decode(t, got)
	if m["password"] != phImgPass || m["private_key"] != phImgKey || m["public_key"] != phImgPub {
		t.Fatalf("rejected replace wrote %v", m)
	}

	emptyKeys := imgCredBody(phImgPass, map[string]string{"private_key": "", "public_key": ""})
	if code, b := put(emptyKeys); code != 200 || strings.Contains(b, phImgPass) {
		t.Fatalf("both keys empty = %d %s", code, b)
	}
	code, got = e.cred(t, "GET", path, "")
	if code != 200 {
		t.Fatalf("get password-only = %d %s", code, got)
	}
	m = decode(t, got)
	if m["private_key"] != "" || m["public_key"] != "" || m["password"] != phImgPass {
		t.Fatalf("password-only record %v", m)
	}

	if code, b := e.cred(t, "PUT", "/v1/credentials/images/-bad", ok); code != 400 || !strings.Contains(string(b), "name") || strings.Contains(string(b), phImgPass) {
		t.Fatalf("bad name = %d %s", code, b)
	}
	resp, raw := e.call(t, "PUT", path, "Bearer "+tokA, strings.NewReader(ok), map[string]string{"Content-Type": "text/plain"})
	if resp.StatusCode != 400 || strings.Contains(string(raw), phImgPass) {
		t.Fatalf("wrong content type = %d %s", resp.StatusCode, raw)
	}
}

func TestDeleteImageDropsCredentialWhenNeitherSpellingRemains(t *testing.T) {
	e := newEnv(t)
	e.mustPush(t, "ubuntu2404", []byte("PLACEHOLDER-image-a"))
	e.mustPush(t, "ubuntu2404.qcow2", []byte("PLACEHOLDER-image-b"))
	body := imgCredBody(phImgPass, nil)
	if code, b := e.cred(t, "PUT", "/v1/credentials/images/ubuntu2404.qcow2", body); code != 200 {
		t.Fatalf("put = %d %s", code, b)
	}
	resp, b := e.call(t, "DELETE", "/v1/images/ubuntu2404", "Bearer "+tokA, nil, nil)
	if resp.StatusCode != 204 {
		t.Fatalf("delete one spelling = %d %s", resp.StatusCode, b)
	}
	if code, b := e.cred(t, "GET", "/v1/credentials/images/ubuntu2404", ""); code != 200 || !strings.Contains(string(b), phImgPass) {
		t.Fatalf("credential after one spelling remains = %d %s", code, b)
	}
	resp, _ = e.call(t, "GET", "/v1/images/ubuntu2404.qcow2", "Bearer "+tokA, nil, nil)
	if resp.StatusCode != 200 {
		t.Fatalf("other spelling = %d", resp.StatusCode)
	}
	resp, b = e.call(t, "DELETE", "/v1/images/ubuntu2404.qcow2", "Bearer "+tokA, nil, nil)
	if resp.StatusCode != 204 {
		t.Fatalf("delete last spelling = %d %s", resp.StatusCode, b)
	}
	code, b := e.cred(t, "GET", "/v1/credentials/images/ubuntu2404.qcow2", "")
	if code != 404 || strings.Contains(string(b), phImgPass) {
		t.Fatalf("credential after last spelling = %d %s", code, b)
	}

	e.mustPush(t, "nvme-thin.qcow2", []byte("PLACEHOLDER-image-c"))
	if code, b := e.cred(t, "PUT", "/v1/credentials/images/nvme-thin", body); code != 200 {
		t.Fatalf("put nvme-thin = %d %s", code, b)
	}
	resp, b = e.call(t, "DELETE", "/v1/images/nvme-thin.qcow2", "Bearer "+tokA, nil, nil)
	if resp.StatusCode != 204 {
		t.Fatalf("delete only spelling = %d %s", resp.StatusCode, b)
	}
	code, b = e.cred(t, "GET", "/v1/credentials/images/nvme-thin.qcow2", "")
	if code != 404 || strings.Contains(string(b), phImgPass) {
		t.Fatalf("credential after only spelling = %d %s", code, b)
	}
}
