package vmtool

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"gopkg.in/yaml.v3"
)

// Image credentials: primitives only. An image's folder .images/<name>/
// holds password.yml and, when the image has a key, id_ed25519 and
// id_ed25519.pub. In store mode it is a cache of the store's record,
// marked by .vmtool-source bound to the image sha256 (an image has no
// libvirt UUID). When to fetch or push is policy and lives in internal/app.
// This path is not image_dir.

const (
	// ImagesDir is the image-credential directory, relative to vmtool's
	// working directory, the same way .machines is.
	ImagesDir = ".images"

	imagePasswordFile = "password.yml"
	imagePrivFile     = "id_ed25519"
	imagePubFile      = "id_ed25519.pub"
)

// imageSHA256Re is the digest form the store already uses: 64 lowercase hex
// digits. A libvirt UUID does not match.
var imageSHA256Re = regexp.MustCompile(`^[0-9a-f]{64}$`)

// ImageCredential is the login stored for one image. PrivateKey and
// PublicKey are the contents of id_ed25519 and id_ed25519.pub; both empty
// means the image has no key.
type ImageCredential struct {
	Username   string
	Password   string
	PrivateKey string
	PublicKey  string
}

// ImageSource is an image directory's .vmtool-source line: "store <sha256>"
// or "pending <sha256>". SHA256 is 64 lowercase hex digits.
type ImageSource struct {
	State  string
	SHA256 string
}

type imagePasswordYAML struct {
	Username string `yaml:"username"`
	Password string `yaml:"password"`
}

// ImageCredDir is .images/<name> after stripping one trailing ".qcow2".
// The path is relative to the process working directory. image_dir is not
// read.
func ImageCredDir(name string) (string, error) {
	n := strings.TrimSuffix(name, ".qcow2")
	if !ValidImageName(n) {
		return "", fmt.Errorf("image %q: not a valid image name", name)
	}
	return filepath.Join(ImagesDir, n), nil
}

// WriteImageCred writes .images/<name>/ (0700) with password.yml and, when
// both key strings are set, id_ed25519 and id_ed25519.pub (each 0600). An
// empty username, an empty password, or one key without the other is
// refused and leaves no directory behind. A password-only record removes
// any key files already there. The marker is not written or removed.
func WriteImageCred(name string, c ImageCredential) error {
	if err := validateImageCred(c); err != nil {
		return fmt.Errorf("credentials for image %s: %w", name, err)
	}
	dir, err := ImageCredDir(name)
	if err != nil {
		return err
	}
	created, err := imageCredDirState(dir)
	if err != nil {
		return err
	}
	parentMissing := false
	if created {
		if _, err := os.Lstat(ImagesDir); os.IsNotExist(err) {
			parentMissing = true
		} else if err != nil {
			return err
		}
	}
	if err := ensureImageCredDir(dir); err != nil {
		if created {
			removeNewImageCred(dir, parentMissing)
		}
		return err
	}
	if err := writeImageCredFiles(dir, c); err != nil {
		if created {
			removeNewImageCred(dir, parentMissing)
		}
		return err
	}
	return nil
}

// ReadImageCred reads .images/<name>/. A missing directory is ErrNotFound.
// An empty username, an empty password, one key file without the other, or
// a marker that is not a 64-hex image digest is an error. No marker file
// means a local record and is not an error.
func ReadImageCred(name string) (ImageCredential, error) {
	dir, err := ImageCredDir(name)
	if err != nil {
		return ImageCredential{}, err
	}
	st, err := os.Lstat(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return ImageCredential{}, fmt.Errorf("credentials for image %s: %w", name, ErrNotFound)
		}
		return ImageCredential{}, err
	}
	if !st.IsDir() {
		return ImageCredential{}, fmt.Errorf("credentials for image %s: not a directory", name)
	}
	b, err := os.ReadFile(filepath.Join(dir, imagePasswordFile))
	if err != nil {
		if os.IsNotExist(err) {
			return ImageCredential{}, fmt.Errorf("credentials for image %s: %s is missing", name, imagePasswordFile)
		}
		return ImageCredential{}, err
	}
	var pw imagePasswordYAML
	// Do not wrap the yaml error: it can quote the file, and the file holds
	// the password.
	if yaml.Unmarshal(b, &pw) != nil {
		return ImageCredential{}, fmt.Errorf("credentials for image %s: invalid %s", name, imagePasswordFile)
	}
	c := ImageCredential{Username: pw.Username, Password: pw.Password}
	priv, privOK, err := readImageKey(filepath.Join(dir, imagePrivFile))
	if err != nil {
		return ImageCredential{}, err
	}
	pub, pubOK, err := readImageKey(filepath.Join(dir, imagePubFile))
	if err != nil {
		return ImageCredential{}, err
	}
	if privOK != pubOK {
		return ImageCredential{}, fmt.Errorf("credentials for image %s: key files must both be present or both be absent", name)
	}
	if privOK && (priv == "" || pub == "") {
		return ImageCredential{}, fmt.Errorf("credentials for image %s: key file is empty", name)
	}
	c.PrivateKey, c.PublicKey = priv, pub
	if err := validateImageCred(c); err != nil {
		return ImageCredential{}, fmt.Errorf("credentials for image %s: %w", name, err)
	}
	if _, _, err := ReadImageSource(dir); err != nil {
		return ImageCredential{}, err
	}
	return c, nil
}

// ReadImageSource reads dir's image marker. ok is false and err is nil when
// the file is absent: an image directory with no marker is a local record,
// not pending. A file that is not "store <64 lowercase hex>" or
// "pending <64 lowercase hex>" returns an error, including a libvirt UUID,
// a bare state word, or any other digest.
func ReadImageSource(dir string) (ImageSource, bool, error) {
	b, err := os.ReadFile(filepath.Join(dir, SourceMarkerFile))
	if os.IsNotExist(err) {
		return ImageSource{}, false, nil
	}
	if err != nil {
		return ImageSource{}, false, err
	}
	m, err := parseImageSource(string(b))
	if err != nil {
		return ImageSource{}, false, err
	}
	return m, true, nil
}

// WriteImageSource writes dir's image marker (0600, atomically). The digest
// must be 64 lowercase hex digits. It does not create dir, so a refused
// marker leaves nothing behind.
func WriteImageSource(dir string, m ImageSource) error {
	if _, err := parseImageSource(m.State + " " + m.SHA256); err != nil {
		return err
	}
	return WriteFileAtomic(filepath.Join(dir, SourceMarkerFile), []byte(m.State+" "+m.SHA256+"\n"), 0o600)
}

func parseImageSource(text string) (ImageSource, error) {
	f := strings.Fields(text)
	if len(f) == 0 || (f[0] != SourceStore && f[0] != SourcePending) {
		return ImageSource{}, fmt.Errorf("invalid image credential marker")
	}
	if len(f) == 1 {
		return ImageSource{}, fmt.Errorf("image credential marker: digest is missing")
	}
	if len(f) != 2 || !imageSHA256Re.MatchString(f[1]) {
		return ImageSource{}, fmt.Errorf("image credential marker: digest must be 64 hex digits")
	}
	return ImageSource{State: f[0], SHA256: f[1]}, nil
}

func validateImageCred(c ImageCredential) error {
	switch {
	case c.Username == "":
		return fmt.Errorf("username is empty")
	case c.Password == "":
		return fmt.Errorf("password is empty")
	case (c.PrivateKey == "") != (c.PublicKey == ""):
		return fmt.Errorf("key files must both be present or both be absent")
	default:
		return nil
	}
}

func imageCredDirState(dir string) (created bool, err error) {
	fi, err := os.Lstat(dir)
	if os.IsNotExist(err) {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	if !fi.IsDir() {
		return false, fmt.Errorf("credentials path %s: not a directory", dir)
	}
	return false, nil
}

func ensureImageCredDir(dir string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	if err := os.Chmod(ImagesDir, 0o700); err != nil {
		return err
	}
	return os.Chmod(dir, 0o700)
}

func removeNewImageCred(dir string, parentMissing bool) {
	os.RemoveAll(dir)
	if parentMissing {
		os.Remove(ImagesDir)
	}
}

func writeImageCredFiles(dir string, c ImageCredential) error {
	pw, err := yaml.Marshal(imagePasswordYAML{Username: c.Username, Password: c.Password})
	if err != nil {
		return err
	}
	if err := WriteFileAtomic(filepath.Join(dir, imagePasswordFile), pw, 0o600); err != nil {
		return err
	}
	if c.PrivateKey != "" {
		if err := WriteFileAtomic(filepath.Join(dir, imagePrivFile), []byte(c.PrivateKey), 0o600); err != nil {
			return err
		}
		return WriteFileAtomic(filepath.Join(dir, imagePubFile), []byte(c.PublicKey), 0o600)
	}
	for _, name := range []string{imagePrivFile, imagePubFile} {
		if err := os.Remove(filepath.Join(dir, name)); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	return nil
}

func readImageKey(path string) (string, bool, error) {
	b, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return string(b), true, nil
}
