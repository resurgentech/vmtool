package app

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/resurgentech/vmtool/pkg/vmtool"
)

// brokenCacheVMs is a host whose manifest lists the image and whose cached
// file is gone: no digest, and getImagePath fails with the reason.
type brokenCacheVMs struct{ storeVMs }

func (*brokenCacheVMs) TemplatePath(string) (string, error) {
	return "", &Error{Kind: KindInternal, Err: errors.New("hv1: cached image /pool/u.qcow2 is missing; it must be uploaded again")}
}

// With no copy here to upload, create says what is wrong with the host's.
func TestCreateSaysWhatIsWrongWithTheHostsCachedImage(t *testing.T) {
	t.Chdir(t.TempDir())
	m := &brokenCacheVMs{}
	err := createOn(t, &Service{Images: LocalImages{Dir: t.TempDir(), Pools: notFound},
		ImageCachePath: filepath.Join(t.TempDir(), vmtool.ImageManifestFile)}, m)
	if !vmtool.IsNotFound(err) || !strings.Contains(err.Error(), "/pool/u.qcow2 is missing") {
		t.Errorf("err = %v, want not found with the host's reason", err)
	}
}
