package hosts

import (
	"fmt"
	"path/filepath"

	"github.com/resurgentech/vmtool/internal/app"
	"github.com/resurgentech/vmtool/pkg/vmtool"
)

// Which file a hypervisor clones an image from. The daemon's image manifest
// says which images it cached, and those are files of the vmtool pool; a file
// of the same name in another pool is someone else's, and libvirt lists its
// pools in no fixed order.

// CachePoolDir is the vmtool pool's directory on host (empty: not named in
// the errors). There is no fallback (in particular not libvirt's "default"
// pool): a host without one cannot cache images.
func CachePoolDir(m app.Manager, host string) (string, error) {
	where, arg := host, host
	if host == "" {
		where, arg = "this host", "<host>"
	}
	pools, err := m.ListPools()
	if err != nil {
		return "", fmt.Errorf("list storage pools: %w", err)
	}
	for _, p := range pools {
		if p.Name == vmtool.HypervisorPool {
			if p.Path == "" || !filepath.IsAbs(p.Path) {
				return "", fmt.Errorf("storage pool %q on %s has no directory path; vmtool caches images there (run `just prereqs %s`)", vmtool.HypervisorPool, where, arg)
			}
			return filepath.Clean(p.Path), nil
		}
	}
	return "", fmt.Errorf("no storage pool %q on %s; vmtool caches images there (run `just prereqs %s`)", vmtool.HypervisorPool, where, arg)
}

// baseImagePath is the path image is cloned from on a hypervisor whose
// libvirt is m and whose manifest is man. A listed image is its file in the
// vmtool pool, or an error naming that file when it is not as recorded: never
// a file of that name in another pool. An image that is not listed is
// ImagePath's answer, the first pool that has it.
func baseImagePath(m app.Manager, man *vmtool.ImageManifest, image string) (string, error) {
	e, listed, err := man.Get(image)
	if err != nil {
		return "", fmt.Errorf("read the image manifest: %w", err)
	}
	if !listed {
		return m.ImagePath(image)
	}
	dir, err := CachePoolDir(m, "")
	if err != nil {
		return "", err
	}
	path := filepath.Join(dir, image)
	if err := e.CheckFile(path); err != nil {
		return "", err
	}
	return path, nil
}

// imageManifest is the daemon's manifest at path (empty:
// vmtool.ImageManifestFile in the working directory, as the server reads it).
func imageManifest(path string) *vmtool.ImageManifest {
	if path == "" {
		path = vmtool.ImageManifestFile
	}
	return vmtool.OpenImageManifest(path)
}

// BaseImagePath implements app.BaseImageFinder.
func (h hypervisorPools) BaseImagePath(image string) (string, error) {
	m := h.Manager
	if t, ok := m.(ThinPools); ok {
		m = t.Manager // the cache is a libvirt pool: the thin helper is not asked
	}
	return baseImagePath(m, imageManifest(h.manifestPath), image)
}

// BaseImagePath keeps app.BaseImageFinder visible through the wrapper; over a
// Manager without it, it is ImagePath.
func (d defaultPools) BaseImagePath(image string) (string, error) {
	return app.BaseImagePath(d.Manager, image)
}

var (
	_ app.BaseImageFinder = hypervisorPools{}
	_ app.BaseImageFinder = defaultPools{}
)
