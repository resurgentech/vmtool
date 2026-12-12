package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/resurgentech/vmtool/pkg/vmtool"
)

// Placeholders only. icPass is the login these tests supply.
const (
	icUser = "bot"
	icPass = "PLACEHOLDER-not-a-secret-4"
	icPriv = "PLACEHOLDER-not-a-secret-5"
	icPub  = "PLACEHOLDER-not-a-secret-6"
)

func clearImageCredEnv(t *testing.T) {
	t.Helper()
	t.Setenv("VMTOOL_SSH_USER", "")
	t.Setenv("VMTOOL_SSH_PASSWORD", "")
	t.Setenv("VMTOOL_SSH_KEYDIR", "")
}

func icSum(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

func icFlags(user, pass, keydir string) ImageCredInput {
	return ImageCredInput{User: user, Pass: pass, KeyDir: keydir, UserSet: true, PassSet: pass != "" || user == "", KeySet: keydir != ""}
}

// icUserOnly is --ssh-user without --ssh-pass.
func icUserOnly(user string) ImageCredInput {
	return ImageCredInput{User: user, UserSet: true}
}

func icCreds(dir string) ImageCredInput {
	return ImageCredInput{CredsDir: dir, CredsSet: true}
}

func icSvc(t *testing.T) (*Service, *fakeStoreServer, *notices) {
	t.Helper()
	t.Chdir(t.TempDir())
	f := newFakeStoreServer(t)
	n := &notices{}
	svc := (&Service{}).WithStore(f.session(t, stTok, n.add))
	return svc, f, n
}

func icLocal(t *testing.T) *Service {
	t.Helper()
	t.Chdir(t.TempDir())
	return &Service{}
}

func writeSupplyDir(t *testing.T, user, pass, priv, pub string) string {
	t.Helper()
	dir := t.TempDir()
	body := "username: " + user + "\npassword: " + pass + "\n"
	if err := os.WriteFile(filepath.Join(dir, "password.yml"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	if priv != "" || pub != "" {
		if err := os.WriteFile(filepath.Join(dir, "id_ed25519"), []byte(priv), 0o600); err != nil {
			t.Fatal(err)
		}
		if pub != "" || priv == "" {
			if err := os.WriteFile(filepath.Join(dir, "id_ed25519.pub"), []byte(pub), 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
	return dir
}

func assertNoImages(t *testing.T) {
	t.Helper()
	if _, err := os.Lstat(vmtool.ImagesDir); !os.IsNotExist(err) {
		t.Fatalf(".images exists: %v", err)
	}
}

func assertLocalRecord(t *testing.T, name string, want vmtool.ImageCredential) {
	t.Helper()
	got, err := vmtool.ReadImageCred(name)
	if err != nil || got != want {
		t.Fatalf("record %+v %v", got.Username, err)
	}
	dir, err := vmtool.ImageCredDir(name)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok, err := vmtool.ReadImageSource(dir); err != nil || ok {
		t.Fatalf("marker ok=%v %v", ok, err)
	}
}

func assertMarker(t *testing.T, name, state, sha string) {
	t.Helper()
	dir, err := vmtool.ImageCredDir(name)
	if err != nil {
		t.Fatal(err)
	}
	got, ok, err := vmtool.ReadImageSource(dir)
	if err != nil || !ok || got.State != state || got.SHA256 != sha {
		t.Fatalf("marker %+v ok=%v %v", got, ok, err)
	}
}

// --creds combined with an ssh flag is the usage sentence, before the
// directory is opened and before a push hashes or uploads.
func TestImageCredUsageBeforeDirectoryOrHash(t *testing.T) {
	notDir := filepath.Join(t.TempDir(), "not-a-dir")
	if err := os.WriteFile(notDir, []byte(icPass), 0o600); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	for _, op := range []string{"images creds", "images push", "templates save"} {
		svc := icLocal(t)
		in := icCreds(notDir)
		in.UserSet = true
		in.User = icUser
		_, err := SupplyImageCred(op, "ubuntu2404", in)
		want := op + ": --creds cannot be combined with --ssh-user, --ssh-pass, or --ssh-keydir"
		var ue *ImageCredUsageError
		if err == nil || err.Error() != want || !errors.As(err, &ue) || strings.Contains(err.Error(), icPass) {
			t.Fatalf("%s: %v", op, err)
		}
		assertNoImages(t)
		_ = svc
	}

	svc, f, _ := icSvc(t)
	file := filepath.Join(t.TempDir(), "ubuntu2404.qcow2")
	body := []byte("PLACEHOLDER-image-bytes")
	if err := os.WriteFile(file, body, 0o644); err != nil {
		t.Fatal(err)
	}
	hashed := false
	in := icCreds(notDir)
	in.PassSet = true
	in.Pass = icPass
	_, err := svc.PushSuppliedImage(ctx, file, "", in, func() { hashed = true }, nil)
	want := "images push: --creds cannot be combined with --ssh-user, --ssh-pass, or --ssh-keydir"
	if err == nil || err.Error() != want || hashed || f.blobWrites.Load() != 0 || strings.Contains(err.Error(), icPass) {
		t.Fatalf("push usage: hashed %v writes %d err %v", hashed, f.blobWrites.Load(), err)
	}
	if _, err := os.Lstat(vmtool.ImageManifestFile); !os.IsNotExist(err) {
		t.Fatal("image was hashed")
	}
	assertNoImages(t)
}

func TestImageCredSupplyRefusalsLeaveNoDirectory(t *testing.T) {
	clearImageCredEnv(t)
	ctx := context.Background()
	t.Run("user without password", func(t *testing.T) {
		svc := icLocal(t)
		t.Setenv("VMTOOL_SSH_PASSWORD", icPass)
		err := svc.ImagesCreds(ctx, "ubuntu2404", icUserOnly(icUser))
		if err == nil || strings.Contains(err.Error(), icPass) {
			t.Fatal(err)
		}
		assertNoImages(t)
	})
	t.Run("password without user", func(t *testing.T) {
		svc := icLocal(t)
		t.Setenv("VMTOOL_SSH_USER", icUser)
		err := svc.ImagesCreds(ctx, "ubuntu2404", ImageCredInput{Pass: icPass, PassSet: true})
		if err == nil || strings.Contains(err.Error(), icPass) {
			t.Fatal(err)
		}
		assertNoImages(t)
	})
	t.Run("keydir without both flags", func(t *testing.T) {
		svc := icLocal(t)
		dir := writeSupplyDir(t, icUser, icPass, icPriv, icPub)
		err := svc.ImagesCreds(ctx, "ubuntu2404", ImageCredInput{KeyDir: dir, KeySet: true})
		if err == nil || strings.Contains(err.Error(), icPriv) {
			t.Fatal(err)
		}
		assertNoImages(t)
	})
	t.Run("empty password", func(t *testing.T) {
		svc := icLocal(t)
		err := svc.ImagesCreds(ctx, "ubuntu2404", ImageCredInput{User: icUser, UserSet: true, PassSet: true})
		if err == nil || strings.Contains(err.Error(), "empty") == false {
			t.Fatal(err)
		}
		assertNoImages(t)
	})
	t.Run("half keydir", func(t *testing.T) {
		svc := icLocal(t)
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "id_ed25519"), []byte(icPriv), 0o600); err != nil {
			t.Fatal(err)
		}
		err := svc.ImagesCreds(ctx, "ubuntu2404", icFlags(icUser, icPass, dir))
		if err == nil || strings.Contains(err.Error(), icPriv) {
			t.Fatal(err)
		}
		assertNoImages(t)
	})
	t.Run("half creds directory", func(t *testing.T) {
		svc := icLocal(t)
		dir := writeSupplyDir(t, icUser, icPass, icPriv, "")
		err := svc.ImagesCreds(ctx, "ubuntu2404", icCreds(dir))
		if err == nil || strings.Contains(err.Error(), icPass) || strings.Contains(err.Error(), icPriv) {
			t.Fatal(err)
		}
		assertNoImages(t)
	})
	t.Run("env one side", func(t *testing.T) {
		svc := icLocal(t)
		t.Setenv("VMTOOL_SSH_USER", icUser)
		err := svc.ImagesCreds(ctx, "ubuntu2404", ImageCredInput{})
		if err == nil || strings.Contains(err.Error(), icUser) {
			t.Fatal(err)
		}
		assertNoImages(t)
	})
	t.Run("env keydir only", func(t *testing.T) {
		svc := icLocal(t)
		t.Setenv("VMTOOL_SSH_KEYDIR", writeSupplyDir(t, icUser, icPass, icPriv, icPub))
		err := svc.ImagesCreds(ctx, "ubuntu2404", ImageCredInput{})
		if err == nil || strings.Contains(err.Error(), icPriv) {
			t.Fatal(err)
		}
		assertNoImages(t)
	})
	t.Run("nothing supplied", func(t *testing.T) {
		svc := icLocal(t)
		err := svc.ImagesCreds(ctx, "ubuntu2404", ImageCredInput{})
		if err == nil || !strings.Contains(err.Error(), "no image credential supplied") {
			t.Fatal(err)
		}
		assertNoImages(t)
	})
}

func TestImageCredSupplyPrecedence(t *testing.T) {
	ctx := context.Background()
	t.Run("flags override env", func(t *testing.T) {
		svc := icLocal(t)
		t.Setenv("VMTOOL_SSH_USER", "other")
		t.Setenv("VMTOOL_SSH_PASSWORD", "PLACEHOLDER-not-a-secret-7")
		t.Setenv("VMTOOL_SSH_KEYDIR", writeSupplyDir(t, icUser, icPass, icPriv, icPub))
		if err := svc.ImagesCreds(ctx, "ubuntu2404", icFlags(icUser, icPass, "")); err != nil {
			t.Fatal(err)
		}
		assertLocalRecord(t, "ubuntu2404", vmtool.ImageCredential{Username: icUser, Password: icPass})
	})
	t.Run("creds ignores env", func(t *testing.T) {
		svc := icLocal(t)
		t.Setenv("VMTOOL_SSH_USER", "other")
		t.Setenv("VMTOOL_SSH_PASSWORD", "PLACEHOLDER-not-a-secret-7")
		t.Setenv("VMTOOL_SSH_KEYDIR", writeSupplyDir(t, "other", icPass, icPriv, icPub))
		dir := writeSupplyDir(t, icUser, icPass, "", "")
		// A machine folder's marker is a UUID. It is still a legal --creds.
		if err := os.WriteFile(filepath.Join(dir, vmtool.SourceMarkerFile), []byte("store 00000000-0000-4000-8000-000000000001\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := svc.ImagesCreds(ctx, "ubuntu2404.qcow2", icCreds(dir)); err != nil {
			t.Fatal(err)
		}
		assertLocalRecord(t, "ubuntu2404", vmtool.ImageCredential{Username: icUser, Password: icPass})
	})
	t.Run("env", func(t *testing.T) {
		svc := icLocal(t)
		key := writeSupplyDir(t, icUser, icPass, icPriv, icPub)
		t.Setenv("VMTOOL_SSH_USER", icUser)
		t.Setenv("VMTOOL_SSH_PASSWORD", icPass)
		t.Setenv("VMTOOL_SSH_KEYDIR", key)
		if err := svc.ImagesCreds(ctx, "nvme-thin", ImageCredInput{}); err != nil {
			t.Fatal(err)
		}
		assertLocalRecord(t, "nvme-thin", vmtool.ImageCredential{Username: icUser, Password: icPass, PrivateKey: icPriv, PublicKey: icPub})
	})
	t.Run("missing creds dir does not fall back to env", func(t *testing.T) {
		svc := icLocal(t)
		t.Setenv("VMTOOL_SSH_USER", icUser)
		t.Setenv("VMTOOL_SSH_PASSWORD", icPass)
		err := svc.ImagesCreds(ctx, "ubuntu2404", icCreds(filepath.Join(t.TempDir(), "missing")))
		if err == nil || strings.Contains(err.Error(), icPass) {
			t.Fatal(err)
		}
		assertNoImages(t)
	})
}

func TestImagesCredsStorePolicy(t *testing.T) {
	ctx := context.Background()
	body := []byte("PLACEHOLDER-image-bytes")
	sum := icSum(body)

	t.Run("local mode writes no marker and does not call the store", func(t *testing.T) {
		svc := icLocal(t)
		if err := svc.ImagesCreds(ctx, "ubuntu2404", icFlags(icUser, icPass, "")); err != nil {
			t.Fatal(err)
		}
		assertLocalRecord(t, "ubuntu2404", vmtool.ImageCredential{Username: icUser, Password: icPass})
	})

	t.Run("store down at the start is local", func(t *testing.T) {
		svc, f, n := icSvc(t)
		f.down.Store(true)
		if err := svc.ImagesCreds(ctx, "ubuntu2404", icFlags(icUser, icPass, "")); err != nil {
			t.Fatal(err)
		}
		assertLocalRecord(t, "ubuntu2404", vmtool.ImageCredential{Username: icUser, Password: icPass})
		if f.imageGets.Load() != 0 || f.imageCredPuts.Load() != 0 {
			t.Fatalf("gets %d puts %d", f.imageGets.Load(), f.imageCredPuts.Load())
		}
		for _, line := range n.list {
			if strings.Contains(line, "credentials for image") || strings.Contains(line, icPass) {
				t.Fatalf("notice %q", line)
			}
		}
	})

	t.Run("no blob writes only .images", func(t *testing.T) {
		svc, f, n := icSvc(t)
		if err := svc.ImagesCreds(ctx, "ubuntu2404", icFlags(icUser, icPass, "")); err != nil {
			t.Fatal(err)
		}
		assertLocalRecord(t, "ubuntu2404", vmtool.ImageCredential{Username: icUser, Password: icPass})
		if f.imageCredPuts.Load() != 0 || f.blobWrites.Load() != 0 || len(n.list) != 0 {
			t.Fatalf("puts %d writes %d notes %v", f.imageCredPuts.Load(), f.blobWrites.Load(), n.list)
		}
	})

	t.Run("other spelling is sealed and marked store", func(t *testing.T) {
		svc, f, n := icSvc(t)
		f.mu.Lock()
		f.images["ubuntu2404.qcow2"] = body
		f.mu.Unlock()
		if err := svc.ImagesCreds(ctx, "ubuntu2404", icFlags(icUser, icPass, "")); err != nil {
			t.Fatal(err)
		}
		assertMarker(t, "ubuntu2404", vmtool.SourceStore, sum)
		f.mu.Lock()
		got := f.imageCreds["ubuntu2404"]
		f.mu.Unlock()
		if f.imageCredPuts.Load() != 1 || f.blobWrites.Load() != 0 || got["password"] != icPass || got["username"] != icUser || len(n.list) != 0 {
			t.Fatalf("puts %d cred %v notes %v", f.imageCredPuts.Load(), got["username"], n.list)
		}
	})

	t.Run("credential put failure marks pending and succeeds", func(t *testing.T) {
		svc, f, n := icSvc(t)
		f.mu.Lock()
		f.images["nvme-thin"] = body
		f.mu.Unlock()
		f.failImageCred.Store(true)
		if err := svc.ImagesCreds(ctx, "nvme-thin.qcow2", icFlags(icUser, icPass, "")); err != nil {
			t.Fatal(err)
		}
		assertMarker(t, "nvme-thin", vmtool.SourcePending, sum)
		want := "127.0.0.1: the store could not be reached; credentials for image nvme-thin are only on this machine (.images/nvme-thin/)"
		if len(n.list) != 1 || n.list[0] != want || strings.Contains(n.list[0], icPass) {
			t.Fatalf("notes %q", n.list)
		}
	})
}

func TestImagesPushSuppliedRecord(t *testing.T) {
	ctx := context.Background()
	body := []byte("PLACEHOLDER-image-bytes")
	sum := icSum(body)

	t.Run("requires a supply before hashing", func(t *testing.T) {
		svc, f, _ := icSvc(t)
		file := filepath.Join(t.TempDir(), "ubuntu2404.qcow2")
		if err := os.WriteFile(file, body, 0o644); err != nil {
			t.Fatal(err)
		}
		hashed := false
		_, err := svc.PushSuppliedImage(ctx, file, "", ImageCredInput{}, func() { hashed = true }, nil)
		if err == nil || !strings.Contains(err.Error(), "no image credential supplied") || hashed || f.blobWrites.Load() != 0 {
			t.Fatalf("hashed %v writes %d err %v", hashed, f.blobWrites.Load(), err)
		}
		assertNoImages(t)
	})

	t.Run("local mode keeps .images and returns no store", func(t *testing.T) {
		svc := icLocal(t)
		file := filepath.Join(t.TempDir(), "ubuntu2404.qcow2")
		if err := os.WriteFile(file, body, 0o644); err != nil {
			t.Fatal(err)
		}
		_, err := svc.PushSuppliedImage(ctx, file, "", icFlags(icUser, icPass, ""), nil, nil)
		if err == nil || !strings.Contains(err.Error(), "no store in use") {
			t.Fatal(err)
		}
		assertLocalRecord(t, "ubuntu2404", vmtool.ImageCredential{Username: icUser, Password: icPass})
	})

	t.Run("stores the blob name and the credential", func(t *testing.T) {
		svc, f, n := icSvc(t)
		file := filepath.Join(t.TempDir(), "base.qcow2")
		if err := os.WriteFile(file, body, 0o644); err != nil {
			t.Fatal(err)
		}
		img, err := svc.PushSuppliedImage(ctx, file, "ubuntu2404.qcow2", icFlags(icUser, icPass, ""), nil, nil)
		if err != nil || img.Name != "ubuntu2404.qcow2" || img.SHA256 != sum {
			t.Fatalf("img %+v %v", img, err)
		}
		if f.blobWrites.Load() != 1 || string(f.images["ubuntu2404.qcow2"]) != string(body) {
			t.Fatalf("writes %d", f.blobWrites.Load())
		}
		assertMarker(t, "ubuntu2404", vmtool.SourceStore, sum)
		if f.imageCreds["ubuntu2404"]["password"] != icPass || len(n.list) != 0 {
			t.Fatal("credential was not stored")
		}
	})

	t.Run("same digest is not a second copy and the credential is replaced", func(t *testing.T) {
		svc, f, _ := icSvc(t)
		f.mu.Lock()
		f.images["ubuntu2404.qcow2"] = append([]byte(nil), body...)
		f.mu.Unlock()
		file := filepath.Join(t.TempDir(), "ubuntu2404.qcow2")
		if err := os.WriteFile(file, body, 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := svc.PushSuppliedImage(ctx, file, "", icFlags(icUser, icPass, ""), nil, nil); err != nil {
			t.Fatal(err)
		}
		next := "PLACEHOLDER-not-a-secret-8"
		if _, err := svc.PushSuppliedImage(ctx, file, "", icFlags(icUser, next, ""), nil, nil); err != nil {
			t.Fatal(err)
		}
		if f.blobWrites.Load() != 0 || string(f.images["ubuntu2404.qcow2"]) != string(body) {
			t.Fatalf("rewrote the blob (%d)", f.blobWrites.Load())
		}
		if f.imageCredPuts.Load() != 2 || f.imageCreds["ubuntu2404"]["password"] != next {
			t.Fatal("credential was not replaced")
		}
		assertMarker(t, "ubuntu2404", vmtool.SourceStore, sum)
	})

	t.Run("credential put failure after the blob marks pending and succeeds", func(t *testing.T) {
		svc, f, n := icSvc(t)
		file := filepath.Join(t.TempDir(), "ubuntu2404.qcow2")
		if err := os.WriteFile(file, body, 0o644); err != nil {
			t.Fatal(err)
		}
		f.failImageCred.Store(true)
		img, err := svc.PushSuppliedImage(ctx, file, "", icFlags(icUser, icPass, ""), nil, nil)
		if err != nil || img == nil || img.SHA256 != sum || f.blobWrites.Load() != 1 {
			t.Fatalf("img %+v writes %d err %v", img, f.blobWrites.Load(), err)
		}
		assertMarker(t, "ubuntu2404", vmtool.SourcePending, sum)
		want := "127.0.0.1: the store could not be reached; credentials for image ubuntu2404 are only on this machine (.images/ubuntu2404/)"
		if len(n.list) != 1 || n.list[0] != want || strings.Contains(want, icPass) && strings.Contains(n.list[0], icPass) {
			t.Fatalf("notes %q", n.list)
		}
		if strings.Contains(n.list[0], icPass) {
			t.Fatal("notice contains the password")
		}
	})
}

// The write REST will call does not read the environment and does not prompt.
func TestWriteImageCredentialIgnoresEnv(t *testing.T) {
	svc, f, _ := icSvc(t)
	body := []byte("PLACEHOLDER-image-bytes")
	f.mu.Lock()
	f.images["ubuntu2404.qcow2"] = body
	f.mu.Unlock()
	t.Setenv("VMTOOL_SSH_USER", "other")
	t.Setenv("VMTOOL_SSH_PASSWORD", "PLACEHOLDER-not-a-secret-9")
	err := svc.WriteImageCredential(context.Background(), "ubuntu2404", vmtool.ImageCredential{Username: icUser, Password: icPass})
	if err != nil {
		t.Fatal(err)
	}
	assertMarker(t, "ubuntu2404", vmtool.SourceStore, icSum(body))
	if f.imageCreds["ubuntu2404"]["username"] != icUser || f.imageCreds["ubuntu2404"]["password"] != icPass {
		t.Fatal("env replaced the record")
	}
}
