package db

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"
)

// Migration 10 adds image_credentials to a database that has only the first
// nine migrations. An image already stored is not given a credential row.
func TestMigration10UpgradesVersion9Database(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "d", "store.db")
	if len(migrations) < 10 {
		t.Fatalf("want at least 10 migrations, have %d", len(migrations))
	}
	d, err := openMigrations(ctx, path, key(1), migrations[:9])
	if err != nil {
		t.Fatal(err)
	}
	if v, _ := d.version(ctx); v != 9 {
		t.Fatalf("opened at version %d, want 9", v)
	}
	must(t, d.PutImage(ctx, Image{Name: "ubuntu2404.qcow2", SHA256: hash, Size: 5}))
	must(t, d.PutVMCredential(ctx, VMCredential{
		Host: "hv1", Name: "ubuntu2404", UUID: phUUID, Username: "PLACEHOLDER-user", Password: phPassword,
	}))
	d.Close()

	d, err = Open(ctx, path, key(1))
	if err != nil {
		t.Fatalf("upgrade: %v", err)
	}
	defer d.Close()
	if v, _ := d.version(ctx); v != len(migrations) || len(migrations) < 10 {
		t.Fatalf("version %d want %d (at least 10)", v, len(migrations))
	}
	img, err := d.GetImage(ctx, "ubuntu2404.qcow2")
	if err != nil || img.SHA256 != hash {
		t.Fatalf("image after upgrade: %+v %v", img, err)
	}
	vm, err := d.GetVMCredential(ctx, "hv1", "ubuntu2404")
	if err != nil || vm.Password != phPassword {
		t.Fatalf("vm credential after upgrade: %+v %v", vm, err)
	}
	var n int
	if err := d.sql.QueryRowContext(ctx, `SELECT count(*) FROM image_credentials`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("image_credentials after upgrade: %d rows, err %v (want 0, no backfill)", n, err)
	}
}

// Ciphertext is bound to image_credentials, the column and the stripped name,
// and does not open as a vm_credentials value. A password-only record seals
// empty key plaintexts, each value under a fresh nonce.
func TestImageCredentialCiphertextBound(t *testing.T) {
	ctx := context.Background()
	d, path := openTemp(t)
	must(t, d.PutImage(ctx, Image{Name: "ubuntu2404", SHA256: hash, Size: 1}))
	must(t, d.PutImage(ctx, Image{Name: "nvme-thin.qcow2", SHA256: hash, Size: 2}))
	if aadImage("password", "ubuntu2404") != `image_credentials|password|"ubuntu2404"` {
		t.Fatalf("aad %q", aadImage("password", "ubuntu2404"))
	}

	must(t, d.PutImageCredential(ctx, ImageCredential{
		Name: "ubuntu2404.qcow2", Username: "PLACEHOLDER-user", Password: phPassword,
	}))
	got, err := d.GetImageCredential(ctx, "ubuntu2404")
	if err != nil || got.Name != "ubuntu2404" || got.Username != "PLACEHOLDER-user" || got.Password != phPassword || got.PrivateKey != "" || got.PublicKey != "" || got.Updated.IsZero() {
		t.Fatalf("password-only %+v %v", got, err)
	}
	if again, err := d.GetImageCredential(ctx, "ubuntu2404.qcow2"); err != nil || again.Password != got.Password || again.Name != "ubuntu2404" {
		t.Fatalf("other spelling %+v %v", again, err)
	}
	// One trailing suffix only, so a second .qcow2 is a different row.
	must(t, d.PutImage(ctx, Image{Name: "ubuntu2404.qcow2.qcow2", SHA256: hash, Size: 4}))
	must(t, d.PutImageCredential(ctx, ImageCredential{
		Name: "ubuntu2404.qcow2.qcow2", Username: "PLACEHOLDER-user", Password: "PLACEHOLDER-not-a-secret-6",
	}))
	if still, err := d.GetImageCredential(ctx, "ubuntu2404.qcow2"); err != nil || still.Password != phPassword || still.Name != "ubuntu2404" {
		t.Fatalf("double suffix collapsed into ubuntu2404: %+v %v", still, err)
	}
	if doubled, err := d.GetImageCredential(ctx, "ubuntu2404.qcow2.qcow2"); err != nil || doubled.Name != "ubuntu2404.qcow2" || doubled.Password != "PLACEHOLDER-not-a-secret-6" {
		t.Fatalf("double suffix %+v %v", doubled, err)
	}

	var user, pass, priv, pub []byte
	if err := d.sql.QueryRowContext(ctx,
		`SELECT username, password, private_key, public_key FROM image_credentials WHERE name=?`,
		"ubuntu2404").Scan(&user, &pass, &priv, &pub); err != nil {
		t.Fatal(err)
	}
	if len(priv) == 0 || len(pub) == 0 {
		t.Fatal("password-only record left a key column empty")
	}
	nonce := func(b []byte) []byte { return b[:12] }
	if bytes.Equal(nonce(user), nonce(pass)) || bytes.Equal(nonce(pass), nonce(priv)) || bytes.Equal(nonce(priv), nonce(pub)) {
		t.Fatal("nonce reused across columns")
	}
	pt, err := d.open(pass, aadImage("password", "ubuntu2404"))
	if err != nil || string(pt) != phPassword {
		t.Fatalf("open with image aad: %v", err)
	}
	if _, err := d.open(pass, aadVM("password", "hv1", "ubuntu2404")); err == nil {
		t.Fatal("image ciphertext opened as a vm_credentials value")
	}
	if _, err := d.open(pass, aadImage("username", "ubuntu2404")); err == nil {
		t.Fatal("password ciphertext opened as username")
	}
	if _, err := d.open(pass, aadImage("password", "nvme-thin")); err == nil {
		t.Fatal("password ciphertext opened under another name")
	}

	must(t, d.PutVMCredential(ctx, VMCredential{Host: "hv1", Name: "ubuntu2404", UUID: phUUID, Username: "PLACEHOLDER-user", Password: "PLACEHOLDER-not-a-secret-5"}))
	if _, err := d.sql.ExecContext(ctx,
		`UPDATE vm_credentials SET password=(SELECT password FROM image_credentials WHERE name=?) WHERE host=? AND name=?`,
		"ubuntu2404", "hv1", "ubuntu2404"); err != nil {
		t.Fatal(err)
	}
	if _, err := d.GetVMCredential(ctx, "hv1", "ubuntu2404"); err == nil {
		t.Fatal("image ciphertext opened as a vm_credentials row")
	}
	if still, err := d.GetImageCredential(ctx, "ubuntu2404"); err != nil || still.Password != phPassword {
		t.Fatalf("image row changed while copying out %+v %v", still, err)
	}

	must(t, d.PutImageCredential(ctx, ImageCredential{
		Name: "nvme-thin", Username: "PLACEHOLDER-user", Password: "PLACEHOLDER-not-a-secret-5",
	}))
	if _, err := d.sql.ExecContext(ctx,
		`UPDATE image_credentials SET password=(SELECT password FROM image_credentials WHERE name=?) WHERE name=?`,
		"ubuntu2404", "nvme-thin"); err != nil {
		t.Fatal(err)
	}
	if _, err := d.GetImageCredential(ctx, "nvme-thin"); err == nil {
		t.Fatal("ciphertext copied onto another name was accepted")
	}
	if _, err := d.sql.ExecContext(ctx, `UPDATE image_credentials SET username=password WHERE name=?`, "ubuntu2404"); err != nil {
		t.Fatal(err)
	}
	if _, err := d.GetImageCredential(ctx, "ubuntu2404"); err == nil {
		t.Fatal("column-swapped ciphertext was accepted")
	}

	must(t, d.PutImageCredential(ctx, ImageCredential{Name: "ubuntu2404", Username: "PLACEHOLDER-user", Password: phPassword}))
	var again []byte
	if err := d.sql.QueryRowContext(ctx, `SELECT password FROM image_credentials WHERE name=?`, "ubuntu2404").Scan(&again); err != nil {
		t.Fatal(err)
	}
	if bytes.Equal(pass, again) || bytes.Equal(pass[:12], again[:12]) {
		t.Fatal("ciphertext or nonce repeated")
	}
	d.Close()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(raw, []byte(phPassword)) || bytes.Contains(raw, []byte("PLACEHOLDER-not-a-secret-5")) || bytes.Contains(raw, []byte("PLACEHOLDER-not-a-secret-6")) {
		t.Fatal("database file holds a password in plain text")
	}
}

// Deleting an image removes the credential row only when neither spelling
// remains, and the image row and the credential row change in one transaction.
func TestDeleteImageDropsImageCredential(t *testing.T) {
	ctx := context.Background()
	d, _ := openTemp(t)
	must(t, d.PutImage(ctx, Image{Name: "ubuntu2404", SHA256: hash, Size: 1}))
	must(t, d.PutImage(ctx, Image{Name: "ubuntu2404.qcow2", SHA256: hash, Size: 2}))
	must(t, d.PutImageCredential(ctx, ImageCredential{Name: "ubuntu2404", Username: "PLACEHOLDER-user", Password: phPassword}))

	must(t, d.DeleteImage(ctx, "ubuntu2404"))
	if _, err := d.GetImage(ctx, "ubuntu2404"); err != ErrNotFound {
		t.Fatalf("deleted spelling still present: %v", err)
	}
	if _, err := d.GetImage(ctx, "ubuntu2404.qcow2"); err != nil {
		t.Fatalf("other spelling: %v", err)
	}
	if _, err := d.GetImageCredential(ctx, "ubuntu2404.qcow2"); err != nil {
		t.Fatalf("credential dropped while a spelling remains: %v", err)
	}

	must(t, d.DeleteImage(ctx, "ubuntu2404.qcow2"))
	if _, err := d.GetImageCredential(ctx, "ubuntu2404"); err != ErrNotFound {
		t.Fatalf("credential remains after the last spelling: %v", err)
	}

	must(t, d.PutImage(ctx, Image{Name: "nvme-thin.qcow2", SHA256: hash, Size: 3}))
	must(t, d.PutImageCredential(ctx, ImageCredential{Name: "nvme-thin", Username: "PLACEHOLDER-user", Password: phPassword}))
	if err := d.DeleteImage(ctx, "nvme-thin"); err != ErrNotFound {
		t.Fatalf("delete of the spelling that was never stored: %v", err)
	}
	if _, err := d.GetImageCredential(ctx, "nvme-thin.qcow2"); err != nil {
		t.Fatalf("credential dropped by a delete that found no image: %v", err)
	}
	must(t, d.DeleteImage(ctx, "nvme-thin.qcow2"))
	if _, err := d.GetImageCredential(ctx, "nvme-thin"); err != ErrNotFound {
		t.Fatalf("credential remains after its only spelling: %v", err)
	}
}
