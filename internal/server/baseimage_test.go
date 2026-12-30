package server

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/resurgentech/vmtool/internal/app"
	"github.com/resurgentech/vmtool/internal/config"
	"github.com/resurgentech/vmtool/internal/hosts"
	"github.com/resurgentech/vmtool/internal/testexec"
	"github.com/resurgentech/vmtool/pkg/vmtool"
)

// Which file a clone comes from when two pools hold the same name: the
// daemon's own cached copy, whatever the order libvirt lists the pools in.

const savedProj = "vmtpl-000000000001"

var poolOrders = map[string][]string{
	"cache pool first": {vmtool.HypervisorPool, "other"},
	"other pool first": {"other", vmtool.HypervisorPool},
}

// baseFixture is the daemon hv1 with a cache pool, another dir pool and the
// thin pool thin-test, which holds img1's image template and the saved
// template proj. The cached img1 and its manifest entry are in place, and the
// other pool holds an unrelated file of the same name.
type baseFixture struct {
	pm            *poolMgr
	srv           http.Handler
	res           *hosts.Resolver
	helper        string // the helper's log
	manifest      string
	cached, other string
}

func newBaseFixture(t *testing.T, role string, order []string) *baseFixture {
	t.Helper()
	t.Chdir(t.TempDir())
	for _, n := range []string{"img1", "u.qcow2"} {
		if err := vmtool.WriteImageCred(n, vmtool.ImageCredential{Username: "bot", Password: "PLACEHOLDER-not-a-secret-4"}); err != nil {
			t.Fatal(err)
		}
	}
	testexec.Ansible(t)
	f := &baseFixture{pm: newPoolMgr(t), helper: filepath.Join(t.TempDir(), "sudo.log")}
	f.pm.order = order
	lv := `{"lv_name":%q,"vg_name":"vg-test","lv_attr":"Vwi-aotz--","lv_size":"1073741824","pool_lv":"thin-test","origin":"","data_percent":"","metadata_percent":"","lv_tags":%q,"lv_time":""}`
	testexec.Stub(t, map[string]string{"sudo": "#!/bin/sh\necho \"$*\" >> '" + f.helper + "'\nprintf '%s' \"$STUB_OUT\"\n"})
	t.Setenv("STUB_OUT", `{"report":[{"lv":[`+
		`{"lv_name":"thin-test","vg_name":"vg-test","lv_attr":"twi-aotz--","lv_size":"64424509440","pool_lv":"","origin":"","data_percent":"1.00","metadata_percent":"1.00","lv_tags":"vmtool_thinpool","lv_time":""},`+
		fmt.Sprintf(lv, thinTpl, "vmtool_template,vmtool_name=img1,vmtool_sha256="+thinSHA+",vmtool_origin=image")+","+
		fmt.Sprintf(lv, savedProj, "vmtool_template,vmtool_name=proj,vmtool_origin=saved")+`]}]}`)

	good := []byte("the image vmtool cached")
	f.cached = f.pm.put(t, vmtool.HypervisorPool, "img1", good, true)
	f.other = f.pm.put(t, "other", "img1", []byte("someone's older file of that name"), true)
	f.manifest = filepath.Join(t.TempDir(), vmtool.ImageManifestFile)
	if role == config.RoleWorkstation {
		f.manifest = vmtool.ImageManifestFile // the hash cache, in the working directory
	}
	f.list(t, "img1", int64(len(good)))
	f.res = hosts.NewWith("hv1", role, nil, func() (app.Manager, func(), error) { return f.pm, func() {}, nil }).
		WithThin(&vmtool.Thin{Helper: "/usr/local/libexec/vmtool-thin"}).WithImageManifest(f.manifest)
	f.srv = handlerFor(&handlers{hosts: f.res, role: role, imageManifest: f.manifest})
	return f
}

func (f *baseFixture) list(t *testing.T, name string, size int64) {
	t.Helper()
	if err := vmtool.OpenImageManifest(f.manifest).Update(func(es map[string]vmtool.ImageEntry) error {
		es[name] = vmtool.ImageEntry{SHA256: thinSHA, Size: size}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

// clones is what was cloned: the libvirt clones, then the thin snapshots.
func (f *baseFixture) clones() []string {
	var out []string
	for _, c := range f.pm.got() {
		if strings.HasPrefix(c, "CloneImage ") {
			out = append(out, c)
		}
	}
	b, _ := os.ReadFile(f.helper)
	for _, l := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		if _, s, ok := strings.Cut(l, "vmtool-thin snapshot "); ok {
			out = append(out, "snapshot "+s)
		}
	}
	return out
}

// cloneRoutes are the ways a base is chosen on the host that holds it: a
// client's getImagePath and cloneVolume (with and without the image's name, as
// an older client sends it), and the create workflow on the host's own Manager
// (vmtool run there). Each returns the first failure, as a status.
var cloneRoutes = map[string]func(f *baseFixture, image, pool string) (int, string){
	"primitives": func(f *baseFixture, image, pool string) (int, string) {
		return pathAndClone(f.srv, image, pool, `,"template":"`+image+`"`)
	},
	"primitives, older client": func(f *baseFixture, image, pool string) (int, string) {
		return pathAndClone(f.srv, image, pool, "")
	},
	"local create": func(f *baseFixture, image, pool string) (int, string) {
		m, done, err := f.res.Resolve("hv1")
		if err != nil {
			return 500, err.Error()
		}
		defer done()
		if _, err = (&app.Service{Tunnel: vmtool.Tunnel{Exe: stubTunnelExe}}).CreateVM(context.Background(), m,
			app.CreateVMInput{Host: "hv1", Name: "vm1", Image: image, Pool: pool, NoWait: true}); err != nil {
			return statusFor(err), err.Error()
		}
		return 201, ""
	},
}

func pathAndClone(srv http.Handler, image, pool, extra string) (int, string) {
	rec := do(srv, "GET", "/v1/hosts/hv1/images/"+image+"/path", "")
	if rec.Code != 200 {
		return rec.Code, rec.Body.String()
	}
	base := strings.TrimSpace(rec.Body.String())
	base = strings.TrimSuffix(strings.TrimPrefix(base, `{"path":`), "}")
	rec = do(srv, "POST", "/v1/hosts/hv1/volumes/clone", `{"base_path":`+base+`,"new_name":"vm1","target_pool":"`+pool+`"`+extra+"}")
	return rec.Code, rec.Body.String()
}

func TestCloneUsesTheCachedImage(t *testing.T) {
	for on, order := range poolOrders {
		for rn, route := range cloneRoutes {
			for _, pool := range []string{"vmtool", "thin-test"} {
				t.Run(on+"/"+rn+"/"+pool, func(t *testing.T) {
					f := newBaseFixture(t, config.RoleHypervisor, order)
					if code, body := route(f, "img1", pool); code != 201 {
						t.Fatalf("%d %s", code, body)
					}
					want := "CloneImage " + f.cached + " vm1 vmtool"
					if pool == "thin-test" {
						want = "snapshot vg-test " + thinTpl + " vm1 vmtool_vol"
					}
					if got := f.clones(); len(got) != 1 || got[0] != want {
						t.Errorf("cloned %q, want %q", got, want)
					}
				})
			}
		}
	}
}

// A listed image whose cached file is not as recorded fails, naming the file;
// the same name in another pool, or a saved template of it, is never used.
func TestCloneOfABrokenCachedImageFails(t *testing.T) {
	breaks := map[string]struct {
		do   func(t *testing.T, f *baseFixture)
		want string
	}{
		"missing": {func(t *testing.T, f *baseFixture) {
			if err := f.pm.DeleteImage("img1", vmtool.HypervisorPool); err != nil {
				t.Fatal(err)
			}
		}, "is missing"},
		"wrong size": {func(t *testing.T, f *baseFixture) {
			f.pm.put(t, vmtool.HypervisorPool, "img1", []byte("short"), true)
		}, "is 5 bytes but the manifest says 23"},
		"a symlink": {func(t *testing.T, f *baseFixture) {
			if err := os.Remove(f.cached); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(f.other, f.cached); err != nil {
				t.Fatal(err)
			}
		}, "is not a regular file"},
	}
	for bn, br := range breaks {
		for on, order := range poolOrders {
			for rn, route := range cloneRoutes {
				for _, pool := range []string{"vmtool", "thin-test"} {
					t.Run(bn+"/"+on+"/"+rn+"/"+pool, func(t *testing.T) {
						f := newBaseFixture(t, config.RoleHypervisor, order)
						// the right size, so only the pool it is in is wrong
						f.pm.put(t, "other", "img1", []byte("THE IMAGE VMTOOL CACHED"), true)
						br.do(t, f)
						code, body := route(f, "img1", pool)
						if code != 500 || !strings.Contains(body, f.cached+" "+br.want) {
							t.Errorf("%d %s, want 500 naming %s: %s", code, body, f.cached, br.want)
						}
						if got := f.clones(); len(got) != 0 {
							t.Errorf("cloned %q", got)
						}
					})
				}
			}
		}
	}
	t.Run("a saved template of that name", func(t *testing.T) {
		f := newBaseFixture(t, config.RoleHypervisor, nil)
		f.list(t, "proj", 9)
		rec := do(f.srv, "GET", "/v1/hosts/hv1/images/proj/path", "")
		if rec.Code != 500 || !strings.Contains(rec.Body.String(), filepath.Join(filepath.Dir(f.cached), "proj")+" is missing") {
			t.Errorf("%d %s", rec.Code, rec.Body)
		}
	})
}

// A name the manifest does not list is looked up as before: every pool, then
// the saved templates.
func TestCloneOfAnUnlistedImageSearchesEveryPool(t *testing.T) {
	for on, order := range poolOrders {
		for rn, route := range cloneRoutes {
			t.Run(on+"/"+rn, func(t *testing.T) {
				f := newBaseFixture(t, config.RoleHypervisor, order)
				other := f.pm.put(t, "other", "u.qcow2", []byte("x"), true)
				if code, body := route(f, "u.qcow2", "vmtool"); code != 201 {
					t.Fatalf("%d %s", code, body)
				}
				if got := f.clones(); len(got) != 1 || got[0] != "CloneImage "+other+" vm1 vmtool" {
					t.Errorf("cloned %q", got)
				}
			})
		}
	}
	f := newBaseFixture(t, config.RoleHypervisor, nil)
	if code, body := pathAndClone(f.srv, "proj", "thin-test", ""); code != 201 {
		t.Fatalf("saved template: %d %s", code, body)
	}
	if got := f.clones(); len(got) != 1 || got[0] != "snapshot vg-test "+savedProj+" vm1 vmtool_vol" {
		t.Errorf("saved template: cloned %q", got)
	}
	if rec := do(f.srv, "GET", "/v1/hosts/hv1/images/nothing/path", ""); rec.Code != 404 {
		t.Errorf("nowhere: %d %s", rec.Code, rec.Body)
	}
}

// A workstation's own local libvirt has no image cache: its image-manifest.yml
// is only a hash cache, and the first pool that has the name answers.
func TestWorkstationCloneIgnoresTheHashCache(t *testing.T) {
	for on, order := range poolOrders {
		for _, rn := range []string{"primitives", "local create"} {
			t.Run(on+"/"+rn, func(t *testing.T) {
				f := newBaseFixture(t, config.RoleWorkstation, order)
				if code, body := cloneRoutes[rn](f, "img1", "other"); code != 201 {
					t.Fatalf("%d %s", code, body)
				}
				want := map[string]string{vmtool.HypervisorPool: f.cached, "other": f.other}[order[0]]
				if got := f.clones(); len(got) != 1 || got[0] != "CloneImage "+want+" vm1 other" {
					t.Errorf("cloned %q, want from %s", got, want)
				}
			})
		}
	}
}

// create from a workstation puts a broken cached copy right before it clones,
// although another pool holds the name.
func TestCreateVMUploadsABrokenCachedImageAgain(t *testing.T) {
	for name, stale := range map[string][]byte{"missing": nil, "wrong size": []byte("short")} {
		for on, order := range poolOrders {
			t.Run(name+"/"+on, func(t *testing.T) {
				data := []byte("the image")
				e := newE2E(t, data)
				e.pm.order = order
				e.pm.put(t, "other", "ubuntu.qcow2", []byte("THE IMAGE"), true)
				if err := vmtool.OpenImageManifest(e.manifest).Update(func(es map[string]vmtool.ImageEntry) error {
					es["ubuntu.qcow2"] = vmtool.ImageEntry{SHA256: hexSum(data), Size: int64(len(data))}
					return nil
				}); err != nil {
					t.Fatal(err)
				}
				if stale != nil {
					e.pm.put(t, vmtool.HypervisorPool, "ubuntu.qcow2", stale, true)
				}
				if _, err := e.create(t, "web", &progressLog{}); err != nil {
					t.Fatal(err)
				}
				if n := puts(e.log); n != 1 {
					t.Errorf("%d uploads, want 1", n)
				}
				cached := filepath.Join(e.pm.dirs[vmtool.HypervisorPool], "ubuntu.qcow2")
				if calls := strings.Join(e.pm.got(), ","); !strings.Contains(calls, "CloneImage "+cached+" web") {
					t.Errorf("not cloned from %s: %s", cached, calls)
				}
			})
		}
	}
}
