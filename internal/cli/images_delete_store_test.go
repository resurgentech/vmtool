package cli

import (
	"strings"
	"testing"
	"time"

	"github.com/resurgentech/vmtool/internal/config"
)

var deleteKeep = map[string]bool{"vmtool images delete": true}

// images delete --store removes the image from the store and leaves the
// others.
func TestImagesDeleteStore(t *testing.T) {
	s := newCLIStore(t)
	dir := storeWorkdir(t, s, storeTok)
	s.images["a.qcow2"], s.updated["a.qcow2"] = []byte("aaaa"), time.Now()
	s.images["b.qcow2"], s.updated["b.qcow2"] = []byte("bb"), time.Now()
	r := runGate(t, dir, deleteKeep, "images", "delete", "--store", "a.qcow2")
	if r.err != nil {
		t.Fatal(r.err)
	}
	if !strings.Contains(r.out, `Image "a.qcow2" deleted from the store`) {
		t.Errorf("stdout %q", r.out)
	}
	s.mu.Lock()
	_, a := s.images["a.qcow2"]
	_, b := s.images["b.qcow2"]
	s.mu.Unlock()
	if a || !b {
		t.Errorf("store after delete: a=%v b=%v", a, b)
	}
}

func TestJSONImagesDeleteStore(t *testing.T) {
	s := newCLIStore(t)
	dir := storeWorkdir(t, s, storeTok)
	s.images["a.qcow2"], s.updated["a.qcow2"] = []byte("aaaa"), time.Now()
	r, o := runJSON(t, dir, "vmtool images delete", "images", "delete", "--store", "a.qcow2")
	if r.code != 0 || len(o) != 2 || o["deleted"] != "a.qcow2" || o["store"] != true {
		t.Errorf("exit %d %v", r.code, o)
	}
}

// A name the store does not hold is not found, and nothing else is removed.
func TestImagesDeleteStoreMissing(t *testing.T) {
	s := newCLIStore(t)
	dir := storeWorkdir(t, s, storeTok)
	s.images["b.qcow2"], s.updated["b.qcow2"] = []byte("bb"), time.Now()
	r, o := runJSON(t, dir, "vmtool images delete", "images", "delete", "--store", "nope.qcow2")
	if r.code == 0 || !strings.Contains(r.errOut, "nope.qcow2") || o != nil {
		t.Errorf("exit %d stdout %v stderr %q", r.code, o, r.errOut)
	}
	if _, ok := s.images["b.qcow2"]; !ok {
		t.Error("another image was removed")
	}
}

// --store names the store; --pool and --host name a host's pool. Together they
// are a usage error, and nothing is deleted.
func TestImagesDeleteStoreWithPoolOrHost(t *testing.T) {
	s := newCLIStore(t)
	dir := storeWorkdir(t, s, storeTok)
	s.images["a.qcow2"], s.updated["a.qcow2"] = []byte("aaaa"), time.Now()
	for _, extra := range [][]string{{"--pool", "fast"}, {"--host", "hv1"}} {
		args := append([]string{"images", "delete", "--store", "a.qcow2"}, extra...)
		r, _ := runJSON(t, dir, "vmtool images delete", args...)
		if r.code != 2 {
			t.Errorf("%v: exit %d, want 2; stderr %q", extra, r.code, r.errOut)
		}
	}
	if _, ok := s.images["a.qcow2"]; !ok {
		t.Error("the image was deleted")
	}
}

// With no store in use the command refuses, like the other store commands.
func TestImagesDeleteStoreNeedsAStore(t *testing.T) {
	t.Setenv(config.TokenEnv, gateToken)
	t.Chdir(t.TempDir())
	dir := writeWorkdir(t, "name: ws\ntoken_sha256: "+config.Hash(gateToken)+"\ntoken_sha512: "+config.Hash512(gateToken)+"\n", "")
	r := runGate(t, dir, deleteKeep, "images", "delete", "--store", "a.qcow2")
	if r.err == nil || !strings.Contains(r.err.Error(), "no store in use") {
		t.Errorf("err %v", r.err)
	}
}
