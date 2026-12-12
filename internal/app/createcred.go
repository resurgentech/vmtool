package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/resurgentech/vmtool/internal/storeclient"
	"github.com/resurgentech/vmtool/pkg/vmtool"
)

// Create and prepare use the image's recorded login. The disk is resolved
// as today, without transferring bytes, and only then is the login resolved.
// A missing record refuses before a fetch, an upload, a template build or a
// VM. Nothing here puts a password or a key into an error or a notice.

// missingImageCred is the refusal for an image that exists and has no login.
// name is the name the caller typed. USER and PASS are literals.
func missingImageCred(op, name string) *Error {
	msg := fmt.Sprintf("image %q has no credential: record one with `vmtool images creds %s --ssh-user USER --ssh-pass PASS`, or `--creds DIR`", name, name)
	return invalid(op, errors.New(msg))
}

// explicitCreateLogin refuses a non-empty --ssh-user or --ssh-pass that is
// not the image's login. An empty flag is the built-in default, not a value,
// and is not compared. The error names the flag and the image, never the value.
func explicitCreateLogin(in CreateVMInput, c vmtool.ImageCredential) error {
	if in.SSHUser != "" && in.SSHUser != c.Username {
		return invalid("create", fmt.Errorf("--ssh-user does not match the credential for image %q", in.Image))
	}
	if in.SSHPass != "" && in.SSHPass != c.Password {
		return invalid("create", fmt.Errorf("--ssh-pass does not match the credential for image %q", in.Image))
	}
	return nil
}

// copyImageLoginToVM writes the image login into the VM's .machines folder.
// The image marker is not copied. The image record is left where it is.
func copyImageLoginToVM(host, vm string, c vmtool.ImageCredential) error {
	return writeCredDir(vmtool.CredsDir(host, vm), VMCredential{
		Username: c.Username, Password: c.Password,
		PrivateKey: c.PrivateKey, PublicKey: c.PublicKey,
	})
}

// probeImage reports that in.Image exists, without a byte fetch, a relay or
// an upload. sha is the store blob's digest when this command is in store
// mode and the store holds either spelling; otherwise "". diskPath is set
// when m is not an ImageStore, from the one ImagePath call, so the caller
// does not ask again. A name that is neither an image nor a saved template
// is today's not-found. A foreign volume is today's conflict.
func (s *Service) probeImage(ctx context.Context, m Manager, in CreateVMInput) (sha, diskPath string, err error) {
	if st, ok := m.(ImageStore); ok {
		sha, err = s.probeCachedImage(ctx, st, in)
		return sha, "", err
	}
	diskPath, err = m.ImagePath(in.Image)
	if err != nil {
		return "", "", wrap("create", err)
	}
	sha, _, _ = s.blobSHA(ctx, in.Image)
	return sha, diskPath, nil
}

// probeCachedImage is probeImage for a host that caches images.
func (s *Service) probeCachedImage(ctx context.Context, st ImageStore, in CreateVMInput) (string, error) {
	rem, err := st.ImageManifest(in.Image)
	if err != nil {
		return "", wrap("create", err)
	}
	if rem.Foreign {
		emit(in, "upload", "error", fmt.Sprintf("image %s on %s is not vmtool's", in.Image, in.Host), "")
		return "", foreignImageErr(in.Image, in.Host, rem.Path)
	}
	local := ""
	if s.Images != nil {
		p, ferr := s.Images.FindImage(in.Image)
		switch {
		case ferr == nil:
			local = p
		case !vmtool.IsNotFound(ferr):
			return "", wrap("create", fmt.Errorf("find local image %s: %w", in.Image, ferr))
		}
	}
	hostHas := rem.SHA256 != ""
	template := false
	if !hostHas && local == "" {
		if tf, ok := st.(TemplateFinder); ok {
			if p, terr := tf.TemplatePath(in.Image); terr == nil {
				if _, _, isLV := vmtool.ParseThinDevPath(p); isLV {
					template = true
				}
			}
		}
	}
	sha, held, askErr := s.blobSHA(ctx, in.Image)
	if hostHas || local != "" || template || held {
		return sha, nil
	}
	if askErr != nil {
		s.noteStage(in, "fetch", fmt.Sprintf("%s: the store could not be asked for %s (%v); using this machine's copy", s.Store.Host(), in.Image, askErr))
	}
	where := "this machine's pools or image_dir"
	if sr, ok := s.Images.(imageSearcher); ok {
		where = sr.Searched()
	}
	return "", &Error{Kind: KindNotFound, Op: "create", Err: fmt.Errorf("image %q is neither in %s nor cached on %s: %w", in.Image, where, in.Host, vmtool.ErrNotFound)}
}

// blobSHA is the digest of the store's blob for name, trying both spellings.
// held is true when the store has the image. askErr is a failure to ask
// (not a 404). Local mode does not contact the store.
func (s *Service) blobSHA(ctx context.Context, name string) (sha string, held bool, askErr error) {
	if !s.storeMode(ctx) {
		return "", false, nil
	}
	cat := s.Store.CatalogFor(ctx)
	var hard error
	for _, spelling := range imageSpellings(name) {
		img, err := cat.Get(ctx, spelling)
		if err != nil {
			if vmtool.IsNotFound(err) || errors.Is(err, storeclient.ErrNotFound) || errors.Is(err, ErrNoStore) {
				continue
			}
			hard = err
			continue
		}
		if img == nil {
			continue
		}
		if img.SHA256 != "" {
			return strings.ToLower(img.SHA256), true, nil
		}
		return "", true, nil
	}
	if hard != nil {
		return "", false, hard
	}
	return "", false, nil
}

// resolveImageLogin is the image's login for op, by the name the caller typed.
// Local mode reads .images and does not contact the store. Store mode uses a
// local record (no marker, or a marker for blobSHA) or fetches the sealed row
// into .images. A pending marker for blobSHA is pushed when the store answers.
// A store or pending marker for a different digest is moved aside, then fetched.
func (s *Service) resolveImageLogin(ctx context.Context, op, name, blobSHA string) (vmtool.ImageCredential, error) {
	dir, err := vmtool.ImageCredDir(name)
	if err != nil {
		return vmtool.ImageCredential{}, invalid(op, fmt.Errorf("invalid image name %q", name))
	}
	st, lerr := os.Lstat(dir)
	switch {
	case lerr == nil && !st.IsDir():
		return vmtool.ImageCredential{}, invalid(op, fmt.Errorf("credentials for image %s: not a directory", name))
	case lerr != nil && !os.IsNotExist(lerr):
		return vmtool.ImageCredential{}, wrap(op, lerr)
	}
	local := lerr == nil
	if !s.storeMode(ctx) {
		return readImageLogin(op, name)
	}
	if local {
		return s.useLocalImageLogin(ctx, op, name, dir, blobSHA)
	}
	return s.fetchImageLogin(ctx, op, name, blobSHA)
}

func readImageLogin(op, name string) (vmtool.ImageCredential, error) {
	c, err := vmtool.ReadImageCred(name)
	if err == nil {
		return c, nil
	}
	if errors.Is(err, vmtool.ErrNotFound) {
		return vmtool.ImageCredential{}, missingImageCred(op, name)
	}
	return vmtool.ImageCredential{}, invalid(op, err)
}

// useLocalImageLogin applies the marker policy. blobSHA empty means the store
// does not hold the image (or could not be asked): the files are the record
// and the marker is not judged stale.
func (s *Service) useLocalImageLogin(ctx context.Context, op, name, dir, blobSHA string) (vmtool.ImageCredential, error) {
	c, err := readImageLogin(op, name)
	if err != nil {
		return vmtool.ImageCredential{}, err
	}
	if blobSHA == "" {
		return c, nil
	}
	src, ok, err := vmtool.ReadImageSource(dir)
	if err != nil {
		return vmtool.ImageCredential{}, invalid(op, err)
	}
	if !ok {
		// No marker: a local record. Do not replace it with a fetch.
		return c, nil
	}
	if src.SHA256 == blobSHA {
		if src.State == vmtool.SourcePending {
			if err := s.repushImageCred(ctx, op, name, blobSHA, c); err != nil {
				return vmtool.ImageCredential{}, err
			}
		}
		return c, nil
	}
	// A store marker for another digest is stale. A pending marker for
	// another digest is treated the same way: set it aside and fetch.
	if _, err := vmtool.MoveStale(dir, time.Now()); err != nil {
		return vmtool.ImageCredential{}, wrap(op, fmt.Errorf("stale credentials for image %s could not be moved aside: %w", name, err))
	}
	return s.fetchImageLogin(ctx, op, name, blobSHA)
}

// repushImageCred PUTs a pending record whose digest is still current.
// Any failure leaves the pending marker, prints the one notice, and does
// not fail the command.
func (s *Service) repushImageCred(ctx context.Context, op, name, sha string, c vmtool.ImageCredential) error {
	if err := s.putImageCredential(ctx, name, c); err != nil {
		s.noter(nil)(s.imageCredLostLine(name))
		return nil
	}
	dir, err := vmtool.ImageCredDir(name)
	if err != nil {
		return invalid(op, fmt.Errorf("invalid image name %q", name))
	}
	if err := vmtool.WriteImageSource(dir, vmtool.ImageSource{State: vmtool.SourceStore, SHA256: sha}); err != nil {
		return wrap(op, err)
	}
	return nil
}

// fetchImageLogin copies the store's sealed row into .images. A 404, or a
// store that cannot be reached when there is no local folder, is the missing
// record. The image bytes are not downloaded.
func (s *Service) fetchImageLogin(ctx context.Context, op, name, sha string) (vmtool.ImageCredential, error) {
	if s.Store == nil || s.Store.client == nil {
		return vmtool.ImageCredential{}, missingImageCred(op, name)
	}
	cctx, cancel := s.credCtx(ctx)
	defer cancel()
	c, err := s.getImageCredEither(cctx, name)
	if err != nil {
		if credNotHeld(err) || credUnreachable(err) {
			return vmtool.ImageCredential{}, missingImageCred(op, name)
		}
		return vmtool.ImageCredential{}, wrap(op, err)
	}
	if err := vmtool.WriteImageCred(name, c); err != nil {
		return vmtool.ImageCredential{}, wrap(op, err)
	}
	if sha != "" {
		dir, err := vmtool.ImageCredDir(name)
		if err != nil {
			return vmtool.ImageCredential{}, invalid(op, fmt.Errorf("invalid image name %q", name))
		}
		if err := vmtool.WriteImageSource(dir, vmtool.ImageSource{State: vmtool.SourceStore, SHA256: sha}); err != nil {
			return vmtool.ImageCredential{}, wrap(op, err)
		}
	}
	return c, nil
}

func (s *Service) getImageCredEither(ctx context.Context, name string) (vmtool.ImageCredential, error) {
	var last error
	for _, spelling := range imageSpellings(name) {
		rec, err := s.Store.client.GetImageCredential(ctx, spelling)
		if err == nil && rec != nil {
			return vmtool.ImageCredential{
				Username: rec.Username, Password: rec.Password,
				PrivateKey: rec.PrivateKey, PublicKey: rec.PublicKey,
			}, nil
		}
		if credNotHeld(err) {
			last = err
			continue
		}
		return vmtool.ImageCredential{}, err
	}
	if last == nil {
		last = storeclient.ErrNotFound
	}
	return vmtool.ImageCredential{}, last
}

// pushCopiedVMLogin pushes the VM folder create just copied, once the domain
// UUID exists. A failed push marks that folder pending, prints the VM notice,
// and does not fail the create. The image record is not touched.
func (s *Service) pushCopiedVMLogin(ctx context.Context, ref VMRef, uuid string, progress ProgressFunc) {
	if uuid == "" || !s.storeMode(ctx) {
		return
	}
	cctx, cancel := s.credCtx(ctx)
	defer cancel()
	s.pushFolder(cctx, ref, uuid, "", s.noter(progress))
}
