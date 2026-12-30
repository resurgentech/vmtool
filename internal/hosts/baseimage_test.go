package hosts

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/resurgentech/vmtool/pkg/vmtool"
)

// dirPools is a thinInner over real directories: ImagePath answers the first
// pool, in listing order, that has a file of the name, as libvirt's does.
type dirPools struct {
	*thinInner
	list []vmtool.PoolInfo
}

func (d dirPools) ListPools() ([]vmtool.PoolInfo, error) { return d.list, nil }

func (d dirPools) ImagePath(name string) (string, error) {
	for _, p := range d.list {
		fp := filepath.Join(p.Path, name)
		if _, err := os.Lstat(fp); err == nil {
			return fp, nil
		}
	}
	return d.thinInner.ImagePath(name)
}

func twoPools(t *testing.T, c cache, otherFirst bool) (dirPools, string) {
	t.Helper()
	other := t.TempDir()
	d := dirPools{&thinInner{}, []vmtool.PoolInfo{
		{Name: "vmtool", Path: c.dir, Active: true, Type: "dir"},
		{Name: "default", Path: other, Active: true, Type: "dir"},
	}}
	if otherFirst {
		d.list[0], d.list[1] = d.list[1], d.list[0]
	}
	return d, filepath.Join(other, "img1")
}

// prepare builds from the daemon's cached file, also when another pool has a
// file of the same name and size.
func TestPrepareTemplateUsesTheCachedImage(t *testing.T) {
	for _, otherFirst := range []bool{false, true} {
		h, c, m := coldFixture(t)
		inner, other := twoPools(t, c, otherFirst)
		b, err := os.ReadFile(c.img)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(other, b, 0o644); err != nil {
			t.Fatal(err)
		}
		m.Manager = inner
		if got, err := m.PrepareTemplate("img1", "thin-test"); err != nil || got.LV != tplLV {
			t.Fatalf("other first %v: %+v, %v", otherFirst, got, err)
		}
		if calls := strings.Join(h.calls(t), "\n"); !strings.Contains(calls, "import vg-test "+bldLV+" "+c.img) {
			t.Errorf("other first %v: not imported from %s:\n%s", otherFirst, c.img, calls)
		}
	}
}

func TestPrepareTemplateOfABrokenCachedImageFails(t *testing.T) {
	for _, otherFirst := range []bool{false, true} {
		for want, brk := range map[string]func(string) error{
			"is missing": os.Remove,
			"is 3 bytes but the manifest says 72; it must be uploaded again": func(p string) error { return os.WriteFile(p, []byte("abc"), 0o644) },
		} {
			h, c, m := coldFixture(t)
			inner, other := twoPools(t, c, otherFirst)
			if err := os.WriteFile(other, bytes.Repeat([]byte{1}, 72), 0o644); err != nil {
				t.Fatal(err)
			}
			if err := brk(c.img); err != nil {
				t.Fatal(err)
			}
			m.Manager = inner
			_, err := m.PrepareTemplate("img1", "thin-test")
			if err == nil || vmtool.IsNotFound(err) || !strings.Contains(err.Error(), c.img+" "+want) {
				t.Errorf("other first %v: %v, want an error with %q", otherFirst, err, c.img+" "+want)
			}
			if w := h.writes(t); len(w) != 0 {
				t.Errorf("helper writes %q", w)
			}
		}
	}
}

// The clone's own check names the file it looked at.
func TestThinCloneSizeMismatchNamesThePath(t *testing.T) {
	_, c, m := coldFixture(t)
	if err := os.WriteFile(c.img, []byte("abc"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := m.CloneImageFrom("img1", c.img, "vm1", "thin-test", gb20)
	want := fmt.Sprintf("cached image %s is 3 bytes but the manifest says 72; it must be uploaded again", c.img)
	if err == nil || !strings.Contains(err.Error(), want) {
		t.Errorf("err = %v, want %q", err, want)
	}
}
