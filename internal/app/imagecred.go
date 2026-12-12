package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/resurgentech/vmtool/internal/storeclient"
	"github.com/resurgentech/vmtool/pkg/vmtool"
)

// Image credentials for images creds and images push. One supply resolves
// --creds, the ssh flags, or the environment, in that precedence, and writes
// .images/<name>/. The prompt is not here: a caller with a tty (the CLI)
// fills the flags first. REST calls WriteImageCredential with the record
// it already has. Nothing in this file puts a password, a key, or a request
// body into an error or a notice.

const (
	envSSHUser     = "VMTOOL_SSH_USER"
	envSSHPass     = "VMTOOL_SSH_PASSWORD"
	envSSHKeyDir   = "VMTOOL_SSH_KEYDIR"
	supplyPassFile = "password.yml"
	supplyPrivFile = "id_ed25519"
	supplyPubFile  = "id_ed25519.pub"
)

// ImageCredInput is what a command was given. A Set field is an explicit
// flag, including an explicit empty one; an empty string with Set false was
// not on the command line. The environment is not part of this value.
// Inline is a complete record from REST. NoEnv skips VMTOOL_SSH_*: the
// workstation sets it so a save with no folder and no object does not read
// the server's environment. The CLI leaves both unset.
type ImageCredInput struct {
	CredsDir  string
	User      string
	Pass      string
	KeyDir    string
	CredsSet  bool
	UserSet   bool
	PassSet   bool
	KeySet    bool
	Inline    vmtool.ImageCredential
	InlineSet bool
	NoEnv     bool
}

// NeedsPrompt reports that nothing was supplied and the environment is
// empty, so a tty caller may ask. The app itself never prompts.
func (in ImageCredInput) NeedsPrompt() bool {
	if in.CredsSet || in.CredsDir != "" || in.UserSet || in.PassSet || in.KeySet || in.InlineSet || in.NoEnv {
		return false
	}
	return os.Getenv(envSSHUser) == "" && os.Getenv(envSSHPass) == "" && os.Getenv(envSSHKeyDir) == ""
}

// ImageCredUsageError is the refusal for --creds combined with an ssh flag.
// It is not an *Error: the CLI maps it to exit 2 before any other work.
// Op is the command's own operation, so a later command can use the same check.
type ImageCredUsageError struct {
	Op string
}

func (e *ImageCredUsageError) Error() string {
	return e.Op + ": --creds cannot be combined with --ssh-user, --ssh-pass, or --ssh-keydir"
}

// SupplyImageCred resolves in for op and writes the local record for name.
// It does not call the store and it does not prompt. A usage conflict is
// returned before the creds directory is opened.
func SupplyImageCred(op, name string, in ImageCredInput) (vmtool.ImageCredential, error) {
	c, err := resolveImageCred(op, in)
	if err != nil {
		return vmtool.ImageCredential{}, err
	}
	if err := writeLocalImageCred(op, name, c); err != nil {
		return vmtool.ImageCredential{}, err
	}
	return c, nil
}

// ImagesCreds writes the supplied record for name and, in store mode, the
// store's copy when the store holds the image under either spelling.
func (s *Service) ImagesCreds(ctx context.Context, name string, in ImageCredInput) error {
	c, err := SupplyImageCred("images creds", name, in)
	if err != nil {
		return err
	}
	return s.syncImageCred(ctx, "images creds", name, "", c)
}

// WriteImageCredential writes c for name and applies the same store policy
// as ImagesCreds. It does not read flags, the environment, or a terminal.
// REST calls this.
func (s *Service) WriteImageCredential(ctx context.Context, name string, c vmtool.ImageCredential) error {
	if err := writeLocalImageCred("images creds", name, c); err != nil {
		return err
	}
	return s.syncImageCred(ctx, "images creds", name, "", c)
}

// PushSuppliedImage resolves the record, writes .images/<name>/, then pushes
// the file the way PushImage does. The credential PUT runs after the bytes,
// including when the store already has this digest and does not take a second
// copy. A push that is not in store mode returns the usual no-store error
// and leaves the local record in place.
func (s *Service) PushSuppliedImage(ctx context.Context, path, name string, in ImageCredInput, onHash func(), progress func(sent, total int64)) (*StoreImage, error) {
	if name == "" {
		name = filepath.Base(path)
	}
	c, err := SupplyImageCred("images push", name, in)
	if err != nil {
		return nil, err
	}
	img, err := s.PushImage(ctx, path, name, onHash, progress)
	if err != nil {
		return nil, err
	}
	if err := s.syncImageCred(ctx, "images push", name, img.SHA256, c); err != nil {
		return nil, err
	}
	return img, nil
}

// inlineImageCred checks a record REST already holds. Errors name the field
// and never include a value.
func inlineImageCred(c vmtool.ImageCredential) (vmtool.ImageCredential, error) {
	if c.Username == "" {
		return vmtool.ImageCredential{}, errors.New("username is empty")
	}
	if c.Password == "" {
		return vmtool.ImageCredential{}, errors.New("password is empty")
	}
	if (c.PrivateKey == "") != (c.PublicKey == "") {
		return vmtool.ImageCredential{}, errors.New("private_key and public_key must both be present or both be absent")
	}
	return c, nil
}

func resolveImageCred(op string, in ImageCredInput) (vmtool.ImageCredential, error) {
	creds := in.CredsSet || in.CredsDir != ""
	flags := in.UserSet || in.PassSet || in.KeySet
	// Before any directory is opened, and before the environment is read.
	if creds && flags {
		return vmtool.ImageCredential{}, &ImageCredUsageError{Op: op}
	}
	if in.InlineSet {
		if creds || flags {
			return vmtool.ImageCredential{}, invalid(op, errors.New("a credential object cannot be combined with --creds or --ssh-*"))
		}
		c, err := inlineImageCred(in.Inline)
		if err != nil {
			return vmtool.ImageCredential{}, invalid(op, err)
		}
		return c, nil
	}
	if creds {
		if in.CredsDir == "" {
			return vmtool.ImageCredential{}, invalid(op, errors.New("--creds requires a directory"))
		}
		c, err := readSupplyDir(in.CredsDir)
		if err != nil {
			return vmtool.ImageCredential{}, invalid(op, err)
		}
		return c, nil
	}
	if flags {
		if in.KeySet && (!in.UserSet || !in.PassSet) {
			return vmtool.ImageCredential{}, invalid(op, errors.New("--ssh-keydir requires --ssh-user and --ssh-pass"))
		}
		if !in.UserSet || !in.PassSet {
			return vmtool.ImageCredential{}, invalid(op, errors.New("--ssh-user and --ssh-pass are both required"))
		}
		if in.User == "" {
			return vmtool.ImageCredential{}, invalid(op, errors.New("username is empty"))
		}
		if in.Pass == "" {
			return vmtool.ImageCredential{}, invalid(op, errors.New("password is empty"))
		}
		c := vmtool.ImageCredential{Username: in.User, Password: in.Pass}
		if in.KeySet {
			priv, pub, err := readKeyDir(in.KeyDir)
			if err != nil {
				return vmtool.ImageCredential{}, invalid(op, err)
			}
			c.PrivateKey, c.PublicKey = priv, pub
		}
		return c, nil
	}
	if in.NoEnv {
		return vmtool.ImageCredential{}, invalid(op, errors.New("no image credential supplied"))
	}
	user := os.Getenv(envSSHUser)
	pass := os.Getenv(envSSHPass)
	keydir := os.Getenv(envSSHKeyDir)
	if user == "" && pass == "" && keydir == "" {
		return vmtool.ImageCredential{}, invalid(op, errors.New("no image credential supplied"))
	}
	if user == "" || pass == "" {
		return vmtool.ImageCredential{}, invalid(op, errors.New(envSSHUser+" and "+envSSHPass+" must each be set"))
	}
	c := vmtool.ImageCredential{Username: user, Password: pass}
	if keydir != "" {
		priv, pub, err := readKeyDir(keydir)
		if err != nil {
			return vmtool.ImageCredential{}, invalid(op, err)
		}
		c.PrivateKey, c.PublicKey = priv, pub
	}
	return c, nil
}

// readSupplyDir reads a --creds directory: password.yml, and both key files
// or neither. A .vmtool-source marker (a machine folder's UUID line) is ignored.
// Errors name the problem and never include the file's contents.
func readSupplyDir(dir string) (vmtool.ImageCredential, error) {
	st, err := os.Lstat(dir)
	if err != nil || !st.IsDir() {
		return vmtool.ImageCredential{}, errors.New("--creds requires a directory")
	}
	b, err := os.ReadFile(filepath.Join(dir, supplyPassFile))
	if err != nil {
		return vmtool.ImageCredential{}, errors.New("password.yml is missing")
	}
	var pw struct {
		Username string `yaml:"username"`
		Password string `yaml:"password"`
	}
	// Do not wrap the yaml error: it can quote the password.
	if yaml.Unmarshal(b, &pw) != nil {
		return vmtool.ImageCredential{}, errors.New("invalid password.yml")
	}
	if pw.Username == "" {
		return vmtool.ImageCredential{}, errors.New("username is empty")
	}
	if pw.Password == "" {
		return vmtool.ImageCredential{}, errors.New("password is empty")
	}
	priv, pub, err := readOptionalKeys(dir)
	if err != nil {
		return vmtool.ImageCredential{}, err
	}
	return vmtool.ImageCredential{Username: pw.Username, Password: pw.Password, PrivateKey: priv, PublicKey: pub}, nil
}

// readKeyDir is --ssh-keydir: both key files, both non-empty. Neither file
// is not a password-only record.
func readKeyDir(dir string) (string, string, error) {
	st, err := os.Lstat(dir)
	if err != nil || !st.IsDir() {
		return "", "", errors.New("--ssh-keydir requires a directory")
	}
	priv, pub, err := readOptionalKeys(dir)
	if err != nil {
		return "", "", err
	}
	if priv == "" && pub == "" {
		return "", "", errors.New("key files must both be present or both be absent")
	}
	return priv, pub, nil
}

func readOptionalKeys(dir string) (string, string, error) {
	priv, privOK, err := readSupplyKey(filepath.Join(dir, supplyPrivFile))
	if err != nil {
		return "", "", err
	}
	pub, pubOK, err := readSupplyKey(filepath.Join(dir, supplyPubFile))
	if err != nil {
		return "", "", err
	}
	if privOK != pubOK {
		return "", "", errors.New("key files must both be present or both be absent")
	}
	if privOK && (priv == "" || pub == "") {
		return "", "", errors.New("key file is empty")
	}
	return priv, pub, nil
}

// readSupplyKey reports the file's contents. ok is false when it is absent.
// A read error is not wrapped with the contents.
func readSupplyKey(path string) (string, bool, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return "", false, nil
		}
		return "", false, errors.New("cannot read key file")
	}
	return string(b), true, nil
}

// writeLocalImageCred writes the folder and clears any marker, so the record
// is local until a store write marks it. An invalid name is refused before
// the directory is created.
func writeLocalImageCred(op, name string, c vmtool.ImageCredential) error {
	dir, err := vmtool.ImageCredDir(name)
	if err != nil {
		return invalid(op, fmt.Errorf("invalid image name %q", name))
	}
	if err := vmtool.WriteImageCred(name, c); err != nil {
		return invalid(op, err)
	}
	if err := os.Remove(filepath.Join(dir, vmtool.SourceMarkerFile)); err != nil && !os.IsNotExist(err) {
		return wrap(op, err)
	}
	return nil
}

// syncImageCred pushes the record when this command is in store mode and the
// digest is known. sha empty means look the blob up (images creds). No blob
// leaves the folder local: there is no digest to mark pending. A credential
// PUT that does not reach the store marks pending and succeeds with one notice.
func (s *Service) syncImageCred(ctx context.Context, op, name, sha string, c vmtool.ImageCredential) error {
	if !s.storeMode(ctx) {
		return nil
	}
	if sha == "" {
		var err error
		sha, err = s.lookupImageSHA(ctx, op, name)
		if err != nil || sha == "" {
			return err
		}
	}
	return s.markImageCred(ctx, op, name, strings.ToLower(sha), c)
}

// imageSpellings is the name and the other spelling (one trailing .qcow2).
func imageSpellings(name string) []string {
	stripped := strings.TrimSuffix(name, ".qcow2")
	if stripped == name {
		return []string{name, name + ".qcow2"}
	}
	return []string{name, stripped}
}

func (s *Service) lookupImageSHA(ctx context.Context, op, name string) (string, error) {
	cat := s.Store.CatalogFor(ctx)
	var hard error
	for _, spelling := range imageSpellings(name) {
		img, err := cat.Get(ctx, spelling)
		if err != nil {
			if vmtool.IsNotFound(err) || errors.Is(err, storeclient.ErrNotFound) {
				continue
			}
			hard = err
			continue
		}
		if img != nil && img.SHA256 != "" {
			return strings.ToLower(img.SHA256), nil
		}
	}
	if hard != nil {
		return "", wrap(op, hard)
	}
	return "", nil
}

func (s *Service) markImageCred(ctx context.Context, op, name, sha string, c vmtool.ImageCredential) error {
	dir, err := vmtool.ImageCredDir(name)
	if err != nil {
		return invalid(op, fmt.Errorf("invalid image name %q", name))
	}
	err = s.putImageCredential(ctx, name, c)
	switch {
	case err == nil:
		if werr := vmtool.WriteImageSource(dir, vmtool.ImageSource{State: vmtool.SourceStore, SHA256: sha}); werr != nil {
			return wrap(op, werr)
		}
		return nil
	case credNotHeld(err):
		if rerr := os.Remove(filepath.Join(dir, vmtool.SourceMarkerFile)); rerr != nil && !os.IsNotExist(rerr) {
			return wrap(op, rerr)
		}
		return nil
	case credUnreachable(err):
		if werr := vmtool.WriteImageSource(dir, vmtool.ImageSource{State: vmtool.SourcePending, SHA256: sha}); werr != nil {
			return wrap(op, werr)
		}
		s.noter(nil)(s.imageCredLostLine(name))
		return nil
	default:
		return wrap(op, err)
	}
}

func (s *Service) putImageCredential(ctx context.Context, name string, c vmtool.ImageCredential) error {
	in := storeclient.ImageCredentialInput{Username: c.Username, Password: c.Password}
	if c.PrivateKey != "" {
		in.PrivateKey = &c.PrivateKey
	}
	if c.PublicKey != "" {
		in.PublicKey = &c.PublicKey
	}
	cctx, cancel := s.credCtx(ctx)
	defer cancel()
	_, err := s.Store.client.PutImageCredential(cctx, name, in)
	return err
}

// recordSavedLogin copies the VM's .machines folder to .images/<name>/, or
// resolves in when that folder is absent. It does not call the store and it
// does not create a template volume. A refusal writes nothing.
func recordSavedLogin(host, vm, name string, in ImageCredInput) error {
	const op = "templates save"
	creds := in.CredsSet || in.CredsDir != ""
	flags := in.UserSet || in.PassSet || in.KeySet
	supplied := creds || flags || in.InlineSet
	if creds && flags {
		return &ImageCredUsageError{Op: op}
	}
	dir := vmtool.CredsDir(host, vm)
	st, err := os.Lstat(dir)
	switch {
	case err == nil && st.IsDir():
		if supplied {
			return invalid(op, fmt.Errorf("%s is the login; do not also pass --creds or --ssh-*", dir))
		}
		c, rerr := readSupplyDir(dir)
		if rerr != nil {
			return invalid(op, rerr)
		}
		return writeLocalImageCred(op, name, c)
	case err == nil || os.IsNotExist(err):
	default:
		return wrap(op, errors.New("cannot read VM credential"))
	}
	_, err = SupplyImageCred(op, name, in)
	return err
}

func (s *Service) imageCredLostLine(name string) string {
	stripped := strings.TrimSuffix(name, ".qcow2")
	return fmt.Sprintf("%s: the store could not be reached; credentials for image %s are only on this machine (%s/)",
		s.Store.Host(), stripped, filepath.Join(vmtool.ImagesDir, stripped))
}

func credNotHeld(err error) bool {
	return errors.Is(err, storeclient.ErrNotFound) || vmtool.IsNotFound(err)
}

// credUnreachable is a credential PUT that did not get an answer the store
// accepted or refused as a client error. 401, 403, 409, and any HTTP 4xx
// fail the command. 404 is "not held", handled separately.
func credUnreachable(err error) bool {
	if err == nil || credNotHeld(err) {
		return false
	}
	if errors.Is(err, storeclient.ErrUnauthorized) || errors.Is(err, storeclient.ErrForbidden) || errors.Is(err, storeclient.ErrConflict) {
		return false
	}
	if strings.Contains(err.Error(), "HTTP 4") {
		return false
	}
	return true
}
