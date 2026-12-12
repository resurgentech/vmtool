package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/resurgentech/vmtool/pkg/vmtool"
)

// plantCreateLogin writes a password-only image login in the working directory.
// An empty user or password is the placeholder login these tests use.
func plantCreateLogin(t *testing.T, name, user, pass string) {
	t.Helper()
	if user == "" {
		user = icUser
	}
	if pass == "" {
		pass = icPass
	}
	if err := vmtool.WriteImageCred(name, vmtool.ImageCredential{Username: user, Password: pass}); err != nil {
		t.Fatal(err)
	}
}

// credFetch counts store byte fetches. A missing login must leave it at zero.
type credFetch struct {
	storeVMs
	fetches int
	defined int
}

func (f *credFetch) FetchFromStore(context.Context, string, string, string, int64, func(int64, int64)) error {
	f.fetches++
	return nil
}
func (f *credFetch) Define(vmtool.VMConfig) error { f.defined++; return nil }

func TestCreateMissingImageLogin(t *testing.T) {
	t.Chdir(t.TempDir())
	qcow := []byte("qcow-bytes")
	local := filepath.Join(t.TempDir(), "ubuntu2404.qcow2")
	if err := os.WriteFile(local, qcow, 0o644); err != nil {
		t.Fatal(err)
	}
	f := newFakeStoreServer(t)
	f.mu.Lock()
	f.images["ubuntu2404"] = append([]byte(nil), qcow...)
	f.mu.Unlock()
	var notes []string
	svc := (&Service{
		Images:         ImageSourceFunc(func(string) (string, error) { return local, nil }),
		ImageCachePath: filepath.Join(t.TempDir(), vmtool.ImageManifestFile),
	}).WithStore(f.session(t, stTok, func(l string) { notes = append(notes, l) }))
	m := &credFetch{}
	_, err := svc.CreateVM(context.Background(), m, CreateVMInput{Host: "hv1", Name: "web", Image: "ubuntu2404", NoWait: true})
	want := "create: image \"ubuntu2404\" has no credential: record one with `vmtool images creds ubuntu2404 --ssh-user USER --ssh-pass PASS`, or `--creds DIR`"
	ae := asAppErr(t, err)
	if ae.Kind != KindInvalid || err.Error() != want {
		t.Fatalf("kind %v err %v", ae.Kind, err)
	}
	if m.fetches != 0 || m.uploads != 0 || m.defined != 0 {
		t.Fatalf("fetches %d uploads %d defines %d", m.fetches, m.uploads, m.defined)
	}
	got, rerr := os.ReadFile(local)
	if rerr != nil || string(got) != string(qcow) {
		t.Fatal("local qcow changed")
	}
	f.mu.Lock()
	same := string(f.images["ubuntu2404"]) == string(qcow)
	f.mu.Unlock()
	if !same {
		t.Fatal("store blob changed")
	}
	if exists(vmtool.CredsDir("hv1", "web")) || exists(filepath.Join(vmtool.ImagesDir, "ubuntu2404")) {
		t.Fatal("a VM folder or an image record was written")
	}
	for _, n := range notes {
		if strings.Contains(n, icPass) {
			t.Fatal("a notice carried the password")
		}
	}
}

func TestCreateExplicitLogin(t *testing.T) {
	t.Chdir(t.TempDir())
	plantCreateLogin(t, "u.qcow2", "", "")
	other := "PLACEHOLDER-not-a-secret-9"
	m := &createVMs{ip: "10.0.0.5"}
	_, err := (&Service{}).CreateVM(context.Background(), m, CreateVMInput{
		Host: "hv1", Name: "web", Image: "u.qcow2", DiskSizeGB: 1, NoWait: true,
		SSHUser: icUser, SSHPass: other,
	})
	ae := asAppErr(t, err)
	if ae.Kind != KindInvalid || !strings.Contains(err.Error(), "--ssh-pass does not match the credential for image \"u.qcow2\"") {
		t.Fatalf("mismatch: %v", err)
	}
	if strings.Contains(err.Error(), icPass) || strings.Contains(err.Error(), other) || m.cloneSize != 0 {
		t.Fatal("mismatch leaked a password or cloned")
	}
	_, err = (&Service{}).CreateVM(context.Background(), m, CreateVMInput{
		Host: "hv1", Name: "web", Image: "u.qcow2", NoWait: true,
		SSHUser: icUser, SSHPass: icPass,
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestCreateCopiesImageLogin(t *testing.T) {
	t.Chdir(t.TempDir())
	plantCreateLogin(t, "u.qcow2", "", "")
	m := &createVMs{ip: "10.0.0.5"}
	if _, err := (&Service{}).CreateVM(context.Background(), m, CreateVMInput{Host: "hv1", Name: "web", Image: "u.qcow2", NoWait: true}); err != nil {
		t.Fatal(err)
	}
	vm := vmtool.CredsDir("hv1", "web")
	c, ok, err := readCredDir(vm)
	if err != nil || !ok || c.Username != icUser || c.Password != icPass {
		t.Fatal("VM folder does not hold the image login")
	}
	if _, err := os.Lstat(filepath.Join(vm, vmtool.SourceMarkerFile)); !os.IsNotExist(err) {
		t.Fatal("the image marker was copied into the VM folder")
	}
	if _, err := vmtool.ReadImageCred("u.qcow2"); err != nil {
		t.Fatal("the image record was removed")
	}
}

func TestCreateNocloneKeepsAnExistingFolder(t *testing.T) {
	t.Chdir(t.TempDir())
	plantCreateLogin(t, "u.qcow2", "", "")
	kept := "PLACEHOLDER-not-a-secret-8"
	dir := vmtool.CredsDir("hv1", "web")
	if err := writeCredDir(dir, VMCredential{Username: "kept", Password: kept}); err != nil {
		t.Fatal(err)
	}
	m := &createVMs{ip: "10.0.0.5"}
	if _, err := (&Service{}).CreateVM(context.Background(), m, CreateVMInput{Host: "hv1", Name: "web", Image: "u.qcow2", Noclone: true, NoWait: true}); err != nil {
		t.Fatal(err)
	}
	c, ok, err := readCredDir(dir)
	if err != nil || !ok || c.Username != "kept" || c.Password != kept {
		t.Fatal("noclone overwrote the VM folder")
	}
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	if _, err := (&Service{}).CreateVM(context.Background(), m, CreateVMInput{Host: "hv1", Name: "web2", Image: "u.qcow2", Noclone: true, NoWait: true}); err != nil {
		t.Fatal(err)
	}
	c, ok, err = readCredDir(vmtool.CredsDir("hv1", "web2"))
	if err != nil || !ok || c.Username != icUser || c.Password != icPass {
		t.Fatal("noclone did not copy the image login into an empty folder")
	}
}

func TestCreateNocloneStillRequiresLogin(t *testing.T) {
	t.Chdir(t.TempDir())
	m := &createVMs{}
	_, err := (&Service{}).CreateVM(context.Background(), m, CreateVMInput{Host: "hv1", Name: "web", Image: "u.qcow2", Noclone: true, NoWait: true})
	if ae := asAppErr(t, err); ae.Kind != KindInvalid || !strings.Contains(err.Error(), "has no credential") {
		t.Fatalf("noclone missing: %v", err)
	}
	if exists(vmtool.CredsDir("hv1", "web")) {
		t.Fatal("noclone wrote a VM folder without a login")
	}
}

func TestCreateFetchesSealedLoginBeforeBytes(t *testing.T) {
	t.Chdir(t.TempDir())
	blob := []byte("sealed-image")
	sum := sha256.Sum256(blob)
	sha := hex.EncodeToString(sum[:])
	f := newFakeStoreServer(t)
	f.mu.Lock()
	f.images["ubuntu2404"] = append([]byte(nil), blob...)
	f.imageCreds["ubuntu2404"] = map[string]any{
		"name": "ubuntu2404", "username": icUser, "password": icPass,
		"private_key": "", "public_key": "", "updated": time.Now().UTC(),
	}
	f.mu.Unlock()
	local := filepath.Join(t.TempDir(), "ubuntu2404.qcow2")
	if err := os.WriteFile(local, blob, 0o644); err != nil {
		t.Fatal(err)
	}
	svc := (&Service{
		Images:         ImageSourceFunc(func(string) (string, error) { return local, nil }),
		ImageCachePath: filepath.Join(t.TempDir(), vmtool.ImageManifestFile),
	}).WithStore(f.session(t, stTok, nil))
	m := &credFetch{}
	if _, err := svc.CreateVM(context.Background(), m, CreateVMInput{Host: "hv1", Name: "web", Image: "ubuntu2404", NoWait: true}); err != nil {
		t.Fatal(err)
	}
	if m.fetches != 0 || m.uploads != 1 {
		t.Fatalf("fetches %d uploads %d, want the local bytes uploaded after the login and no store byte fetch", m.fetches, m.uploads)
	}
	c, err := vmtool.ReadImageCred("ubuntu2404")
	if err != nil || c.Password != icPass {
		t.Fatal("the sealed login was not written to .images")
	}
	src, ok, err := vmtool.ReadImageSource(filepath.Join(vmtool.ImagesDir, "ubuntu2404"))
	if err != nil || !ok || src.State != vmtool.SourceStore || src.SHA256 != sha {
		t.Fatalf("marker %+v ok %v err %v", src, ok, err)
	}
}

func TestCreatePushesPendingLogin(t *testing.T) {
	t.Chdir(t.TempDir())
	blob := []byte("pending-image")
	sum := sha256.Sum256(blob)
	sha := hex.EncodeToString(sum[:])
	f := newFakeStoreServer(t)
	f.mu.Lock()
	f.images["ubuntu2404"] = append([]byte(nil), blob...)
	f.mu.Unlock()
	plantCreateLogin(t, "ubuntu2404", "", "")
	dir, err := vmtool.ImageCredDir("ubuntu2404")
	if err != nil {
		t.Fatal(err)
	}
	if err := vmtool.WriteImageSource(dir, vmtool.ImageSource{State: vmtool.SourcePending, SHA256: sha}); err != nil {
		t.Fatal(err)
	}
	var notes []string
	svc := (&Service{}).WithStore(f.session(t, stTok, func(l string) { notes = append(notes, l) }))
	if _, err := svc.CreateVM(context.Background(), &createVMs{ip: "10.0.0.5"}, CreateVMInput{Host: "hv1", Name: "web", Image: "ubuntu2404", NoWait: true}); err != nil {
		t.Fatal(err)
	}
	src, ok, err := vmtool.ReadImageSource(dir)
	if err != nil || !ok || src.State != vmtool.SourceStore || src.SHA256 != sha || f.imageCredPuts.Load() == 0 {
		t.Fatalf("pending was not pushed: %+v puts %d err %v", src, f.imageCredPuts.Load(), err)
	}
	for _, n := range notes {
		if strings.Contains(n, icPass) {
			t.Fatal("a notice carried the password")
		}
	}
}

func TestCreateMovesStaleLoginAside(t *testing.T) {
	t.Chdir(t.TempDir())
	blob := []byte("current-image")
	sum := sha256.Sum256(blob)
	sha := hex.EncodeToString(sum[:])
	f := newFakeStoreServer(t)
	f.mu.Lock()
	f.images["ubuntu2404"] = append([]byte(nil), blob...)
	f.imageCreds["ubuntu2404"] = map[string]any{
		"name": "ubuntu2404", "username": icUser, "password": icPass,
		"private_key": "", "public_key": "", "updated": time.Now().UTC(),
	}
	f.mu.Unlock()
	old := "PLACEHOLDER-not-a-secret-8"
	if err := vmtool.WriteImageCred("ubuntu2404", vmtool.ImageCredential{Username: "old", Password: old}); err != nil {
		t.Fatal(err)
	}
	dir, err := vmtool.ImageCredDir("ubuntu2404")
	if err != nil {
		t.Fatal(err)
	}
	if err := vmtool.WriteImageSource(dir, vmtool.ImageSource{State: vmtool.SourceStore, SHA256: strings.Repeat("ab", 32)}); err != nil {
		t.Fatal(err)
	}
	svc := (&Service{}).WithStore(f.session(t, stTok, nil))
	if _, err := svc.CreateVM(context.Background(), &createVMs{ip: "10.0.0.5"}, CreateVMInput{Host: "hv1", Name: "web", Image: "ubuntu2404", NoWait: true}); err != nil {
		t.Fatal(err)
	}
	c, err := vmtool.ReadImageCred("ubuntu2404")
	if err != nil || c.Username != icUser || c.Password != icPass {
		t.Fatal("the stale login was used")
	}
	src, ok, err := vmtool.ReadImageSource(dir)
	if err != nil || !ok || src.State != vmtool.SourceStore || src.SHA256 != sha {
		t.Fatal("the fetched login was not marked with the current digest")
	}
	ents, err := os.ReadDir(filepath.Join(vmtool.ImagesDir, ".stale"))
	if err != nil || len(ents) != 1 {
		t.Fatalf("stale dir: %v %v", ents, err)
	}
	aside, err := os.ReadFile(filepath.Join(vmtool.ImagesDir, ".stale", ents[0].Name(), "password.yml"))
	if err != nil || !strings.Contains(string(aside), "username: old") || strings.Contains(string(aside), icPass) {
		t.Fatal("the old login was not moved aside")
	}
}

func TestPreparePrefaceRequiresTheImageLogin(t *testing.T) {
	svc := tplSvc(t, true)
	m := &tmplHost{}
	_, err := svc.PrepareTemplate(context.Background(), m, PrepareTemplateInput{Host: "hv1", Image: "img1", Preface: true})
	if ae := asAppErr(t, err); ae.Kind != KindInvalid || !strings.Contains(err.Error(), "prepare_template: image \"img1\" has no credential") {
		t.Fatalf("preface missing: %v", err)
	}
	if m.uploads != 0 || len(m.calls) != 0 {
		t.Fatalf("host was asked: uploads %d calls %q", m.uploads, m.calls)
	}
	plantCreateLogin(t, "img1", "", "")
	m = &tmplHost{}
	if _, err := svc.PrepareTemplate(context.Background(), m, PrepareTemplateInput{Host: "hv1", Image: "img1", Preface: true}); err != nil {
		t.Fatal(err)
	}
	if len(m.calls) != 1 || m.calls[0] != "PrepareTemplate img1 " {
		t.Fatalf("calls %q", m.calls)
	}

	// The daemon does not read .images. A missing record still builds.
	svc = tplSvc(t, true)
	m = &tmplHost{}
	if _, err := svc.PrepareTemplate(context.Background(), m, PrepareTemplateInput{Host: "hv1", Image: "img1"}); err != nil || len(m.calls) != 1 {
		t.Fatalf("daemon prepare: %v calls %q", err, m.calls)
	}
}
