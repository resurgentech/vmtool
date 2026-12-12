package vmtool

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Placeholders only. imagePass is the round-trip secret.
const (
	imagePass = "PLACEHOLDER-not-a-secret-1"
	imagePriv = "PLACEHOLDER-not-a-secret-2"
	imagePub  = "PLACEHOLDER-not-a-secret-3"
	imageSHA  = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	imageUUID = "00000000-0000-4000-8000-000000000001"
)

func TestImageCredRoundTrip(t *testing.T) {
	t.Run("password", func(t *testing.T) {
		t.Chdir(t.TempDir())
		in := ImageCredential{Username: "bot", Password: imagePass}
		if err := WriteImageCred("ubuntu2404", in); err != nil {
			t.Fatal(err)
		}
		dir, err := ImageCredDir("ubuntu2404")
		if err != nil || dir != filepath.Join(".images", "ubuntu2404") {
			t.Fatalf("dir %q %v", dir, err)
		}
		assertMode(t, ".images", 0o700)
		assertMode(t, dir, 0o700)
		assertMode(t, filepath.Join(dir, "password.yml"), 0o600)
		got, err := ReadImageCred("ubuntu2404")
		if err != nil || got != in {
			t.Fatalf("read %+v %v", got, err)
		}
		if _, err := os.Stat(filepath.Join(dir, "id_ed25519")); !os.IsNotExist(err) {
			t.Fatal("password-only record wrote a private key")
		}
		if _, err := os.Stat(filepath.Join(dir, "id_ed25519.pub")); !os.IsNotExist(err) {
			t.Fatal("password-only record wrote a public key")
		}
		if _, err := os.Stat(filepath.Join(dir, SourceMarkerFile)); !os.IsNotExist(err) {
			t.Fatal("local record wrote a marker")
		}
		src, ok, err := ReadImageSource(dir)
		if err != nil || ok || src != (ImageSource{}) {
			t.Fatalf("no marker is local: %+v ok=%v err=%v", src, ok, err)
		}
		// The file is the shape loadAuthDir reads, so a later copy into a
		// VM folder still loads. An empty user must not have been filled in.
		a, aok := loadAuthDir(dir)
		if !aok || a.User != "bot" || a.Password != imagePass || a.KeyPath != "" {
			t.Fatalf("loadAuthDir %+v ok=%v", a, aok)
		}
		// image_dir is a different directory. Nothing is written there.
		if _, err := os.Stat(filepath.Join("images", "ubuntu2404")); !os.IsNotExist(err) {
			t.Fatal("wrote under images/ (image_dir), want .images/")
		}
	})

	t.Run("qcow2 name", func(t *testing.T) {
		t.Chdir(t.TempDir())
		plain, err := ImageCredDir("ubuntu2404")
		if err != nil {
			t.Fatal(err)
		}
		qcow, err := ImageCredDir("ubuntu2404.qcow2")
		if err != nil || qcow != plain {
			t.Fatalf("qcow2 dir %q, plain %q, err %v", qcow, plain, err)
		}
		once, err := ImageCredDir("ubuntu2404.qcow2.qcow2")
		if err != nil || once != filepath.Join(".images", "ubuntu2404.qcow2") {
			t.Fatalf("one suffix only: %q %v", once, err)
		}
		in := ImageCredential{Username: "bot", Password: imagePass}
		if err := WriteImageCred("ubuntu2404.qcow2", in); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(filepath.Join(".images", "ubuntu2404.qcow2")); !os.IsNotExist(err) {
			t.Fatal("record landed at .images/ubuntu2404.qcow2")
		}
		got, err := ReadImageCred("ubuntu2404.qcow2")
		if err != nil || got != in {
			t.Fatalf("read via qcow2 name %+v %v", got, err)
		}
		got, err = ReadImageCred("ubuntu2404")
		if err != nil || got != in {
			t.Fatalf("read via stripped name %+v %v", got, err)
		}
		assertMode(t, plain, 0o700)
		assertMode(t, filepath.Join(plain, "password.yml"), 0o600)
	})

	t.Run("key pair", func(t *testing.T) {
		t.Chdir(t.TempDir())
		in := ImageCredential{Username: "bot", Password: imagePass, PrivateKey: imagePriv, PublicKey: imagePub}
		if err := WriteImageCred("ubuntu2404", in); err != nil {
			t.Fatal(err)
		}
		dir, err := ImageCredDir("ubuntu2404")
		if err != nil {
			t.Fatal(err)
		}
		assertMode(t, dir, 0o700)
		for _, name := range []string{"password.yml", "id_ed25519", "id_ed25519.pub"} {
			assertMode(t, filepath.Join(dir, name), 0o600)
		}
		got, err := ReadImageCred("ubuntu2404")
		if err != nil || got != in {
			t.Fatalf("read %+v %v", got, err)
		}
		a, ok := loadAuthDir(dir)
		if !ok || a.User != "bot" || a.Password != imagePass || a.KeyPath != filepath.Join(dir, "id_ed25519") {
			t.Fatalf("loadAuthDir %+v ok=%v", a, ok)
		}
		// A later password-only write drops the key files and keeps a marker.
		if err := WriteImageSource(dir, ImageSource{State: SourceStore, SHA256: imageSHA}); err != nil {
			t.Fatal(err)
		}
		if err := WriteImageCred("ubuntu2404", ImageCredential{Username: "bot", Password: imagePass}); err != nil {
			t.Fatal(err)
		}
		got, err = ReadImageCred("ubuntu2404")
		if err != nil || got.PrivateKey != "" || got.PublicKey != "" || got.Password != imagePass {
			t.Fatalf("keys not cleared: %+v %v", got, err)
		}
		for _, name := range []string{"id_ed25519", "id_ed25519.pub"} {
			if _, err := os.Stat(filepath.Join(dir, name)); !os.IsNotExist(err) {
				t.Fatalf("%s still present", name)
			}
		}
		src, ok, err := ReadImageSource(dir)
		if err != nil || !ok || src != (ImageSource{State: SourceStore, SHA256: imageSHA}) {
			t.Fatalf("marker after rewrite %+v ok=%v err=%v", src, ok, err)
		}
	})

	t.Run("marker", func(t *testing.T) {
		t.Chdir(t.TempDir())
		if err := WriteImageCred("ubuntu2404", ImageCredential{Username: "bot", Password: imagePass}); err != nil {
			t.Fatal(err)
		}
		dir, err := ImageCredDir("ubuntu2404")
		if err != nil {
			t.Fatal(err)
		}
		for _, state := range []string{SourceStore, SourcePending} {
			if err := WriteImageSource(dir, ImageSource{State: state, SHA256: imageSHA}); err != nil {
				t.Fatal(err)
			}
			got, ok, err := ReadImageSource(dir)
			if err != nil || !ok || got.State != state || got.SHA256 != imageSHA {
				t.Fatalf("%s: %+v ok=%v err=%v", state, got, ok, err)
			}
			assertMode(t, filepath.Join(dir, SourceMarkerFile), 0o600)
			b, err := os.ReadFile(filepath.Join(dir, SourceMarkerFile))
			if err != nil || string(b) != state+" "+imageSHA+"\n" {
				t.Fatalf("marker line %q %v", b, err)
			}
		}
		// The VM writer still accepts a libvirt UUID. The image reader does not.
		if err := WriteSourceMarker(dir, SourceMarker{State: SourceStore, UUID: imageUUID}); err != nil {
			t.Fatal(err)
		}
		if m, ok, err := ReadSourceMarker(dir); err != nil || !ok || m.UUID != imageUUID || m.State != SourceStore {
			t.Fatalf("VM marker parse changed: %+v ok=%v err=%v", m, ok, err)
		}
		if _, ok, err := ReadImageSource(dir); err == nil || ok {
			t.Fatalf("UUID marker accepted: ok=%v err=%v", ok, err)
		}
		if _, err := ReadImageCred("ubuntu2404"); err == nil {
			t.Fatal("UUID marker read as a credential")
		}
		// A bad replacement does not clobber a good marker.
		if err := WriteImageSource(dir, ImageSource{State: SourcePending, SHA256: imageSHA}); err != nil {
			t.Fatal(err)
		}
		for _, bad := range []ImageSource{
			{State: SourceStore, SHA256: imageUUID},
			{State: SourcePending},
			{State: SourceStore, SHA256: strings.Repeat("g", 64)},
			{State: SourceStore, SHA256: strings.Repeat("A", 64)},
			{State: "local", SHA256: imageSHA},
		} {
			if err := WriteImageSource(dir, bad); err == nil {
				t.Fatalf("accepted marker %+v", bad)
			}
			got, ok, err := ReadImageSource(dir)
			if err != nil || !ok || got.SHA256 != imageSHA || got.State != SourcePending {
				t.Fatalf("clobbered by %+v: %+v ok=%v err=%v", bad, got, ok, err)
			}
		}
		for _, line := range []string{
			"store " + imageUUID + "\n",
			"pending\n",
			"store " + strings.Repeat("g", 64) + "\n",
			"store " + strings.Repeat("A", 64) + "\n",
			"store\n",
			"store " + imageSHA + " extra\n",
		} {
			if err := os.WriteFile(filepath.Join(dir, SourceMarkerFile), []byte(line), 0o600); err != nil {
				t.Fatal(err)
			}
			if _, ok, err := ReadImageSource(dir); err == nil || ok {
				t.Fatalf("line %q accepted: ok=%v err=%v", line, ok, err)
			}
			if _, err := ReadImageCred("ubuntu2404"); err == nil {
				t.Fatalf("line %q read as a credential", line)
			}
		}
	})

	t.Run("refuse", func(t *testing.T) {
		t.Chdir(t.TempDir())
		good := ImageCredential{Username: "bot", Password: imagePass, PrivateKey: imagePriv, PublicKey: imagePub}
		bad := []ImageCredential{
			{Password: imagePass, PrivateKey: imagePriv, PublicKey: imagePub},
			{Username: "bot", PrivateKey: imagePriv, PublicKey: imagePub},
			{Username: "bot", Password: imagePass, PrivateKey: imagePriv},
			{Username: "bot", Password: imagePass, PublicKey: imagePub},
		}
		for _, c := range bad {
			err := WriteImageCred("ubuntu2404", c)
			if err == nil {
				t.Fatalf("accepted %+v", c.Username)
			}
			if strings.Contains(err.Error(), imagePass) || strings.Contains(err.Error(), imagePriv) || strings.Contains(err.Error(), imagePub) {
				t.Fatal("refusal error includes a secret")
			}
		}
		for _, name := range []string{"", ".qcow2", "../ubuntu2404", "ubuntu2404/evil", "images/ubuntu2404"} {
			if err := WriteImageCred(name, good); err == nil {
				t.Fatalf("accepted name %q", name)
			}
		}
		if err := WriteImageSource(filepath.Join(".images", "ubuntu2404"), ImageSource{State: SourceStore, SHA256: imageSHA}); err == nil {
			t.Fatal("marker write created a directory")
		}
		ents, err := os.ReadDir(".")
		if err != nil || len(ents) != 0 {
			t.Fatalf("refusal left %v (%v)", ents, err)
		}

		// A refusal does not destroy a record that is already complete.
		if err := WriteImageCred("ubuntu2404", good); err != nil {
			t.Fatal(err)
		}
		if err := WriteImageCred("ubuntu2404", ImageCredential{Username: "bot", PrivateKey: imagePriv}); err == nil {
			t.Fatal("accepted a half pair over an existing record")
		}
		got, err := ReadImageCred("ubuntu2404")
		if err != nil || got != good {
			t.Fatalf("existing record damaged: %+v %v", got, err)
		}
	})

	t.Run("read refuses a partial", func(t *testing.T) {
		t.Chdir(t.TempDir())
		dir := filepath.Join(".images", "ubuntu2404")
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "password.yml"), []byte("username: bot\npassword: \"\"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := ReadImageCred("ubuntu2404"); err == nil {
			t.Fatal("empty password read as a credential")
		}
		if err := os.WriteFile(filepath.Join(dir, "password.yml"), []byte("username: \"\"\npassword: "+imagePass+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := ReadImageCred("ubuntu2404"); err == nil {
			t.Fatal("empty username read as a credential")
		}
		if err := os.WriteFile(filepath.Join(dir, "password.yml"), []byte("username: bot\npassword: "+imagePass+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "id_ed25519"), []byte(imagePriv), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := ReadImageCred("ubuntu2404"); err == nil {
			t.Fatal("half pair read as a credential")
		}
		if _, err := os.Stat(dir); err != nil {
			t.Fatal("read of a half pair removed the directory")
		}
	})

	t.Run("missing", func(t *testing.T) {
		t.Chdir(t.TempDir())
		_, err := ReadImageCred("ubuntu2404")
		if !errors.Is(err, ErrNotFound) {
			t.Fatalf("missing: %v", err)
		}
	})
}

func assertMode(t *testing.T, path string, mode os.FileMode) {
	t.Helper()
	st, err := os.Stat(path)
	if err != nil {
		t.Fatalf("%s: %v", path, err)
	}
	if st.Mode().Perm() != mode {
		t.Fatalf("%s mode %o, want %o", path, st.Mode().Perm(), mode)
	}
}
