package storeclient

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestImageCredentialClientRoundTrip(t *testing.T) {
	var got ImageCredentialInput
	f := newFake(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/credentials/images/ubuntu2404.qcow2" {
			js(w, 404, map[string]string{"error": "not found " + phImgPass})
			return
		}
		if r.Header.Get("Authorization") != "Bearer "+tok {
			js(w, 401, map[string]string{"error": "unauthorized " + tok})
			return
		}
		switch r.Method {
		case http.MethodPut:
			if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
				js(w, 400, map[string]string{"error": "bad request"})
				return
			}
			js(w, 200, map[string]any{"name": "ubuntu2404", "updated": time.Now()})
		case http.MethodGet:
			js(w, 200, map[string]any{
				"name": "ubuntu2404", "username": got.Username, "password": got.Password,
				"private_key": "", "public_key": "", "updated": time.Now(),
			})
		case http.MethodDelete:
			w.WriteHeader(204)
		default:
			js(w, 404, map[string]string{"error": "not found"})
		}
	})
	c := f.client(t, tok)
	ctx := context.Background()
	ref, err := c.PutImageCredential(ctx, "ubuntu2404.qcow2", ImageCredentialInput{
		Username: "PLACEHOLDER-user", Password: phImgPass,
	})
	if err != nil || ref.Name != "ubuntu2404" || ref.Updated.IsZero() {
		t.Fatalf("put %+v %v", ref, err)
	}
	if got.Password != phImgPass || got.Username != "PLACEHOLDER-user" || got.PrivateKey != nil || got.PublicKey != nil {
		t.Fatalf("server got %+v", got)
	}
	cred, err := c.GetImageCredential(ctx, "ubuntu2404.qcow2")
	if err != nil || cred.Name != "ubuntu2404" || cred.Password != phImgPass || cred.PrivateKey != "" {
		t.Fatalf("get %+v %v", cred, err)
	}
	if err := c.DeleteImageCredential(ctx, "ubuntu2404.qcow2"); err != nil {
		t.Fatal(err)
	}
	if _, err := c.GetImageCredential(ctx, "nvme-thin"); !errors.Is(err, ErrNotFound) || strings.Contains(err.Error(), phImgPass) {
		t.Fatalf("missing: %v", err)
	}
}

const phImgPass = "PLACEHOLDER-not-a-secret-4"
