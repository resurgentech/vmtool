package vmtool

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// growEnv is a sandbox for growDiskCommand: stub tools on PATH that log their
// argv, and a temp dir standing in for /sys/class/block.
type growEnv struct {
	dir string
}

func newGrowEnv(t *testing.T, source, fstype, pkname, part, partNum string) *growEnv {
	t.Helper()
	dir := t.TempDir()
	e := &growEnv{dir: dir}
	write := func(name, body string, mode os.FileMode) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), mode); err != nil {
			t.Fatal(err)
		}
	}
	bin := filepath.Join(dir, "bin")
	if err := os.Mkdir(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	stub := func(name, body string) {
		if err := os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\n"+body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	write("source", source+"\n", 0o644)
	write("fstype", fstype+"\n", 0o644)
	write("pkname", pkname+"\n", 0o644)
	write("gp_rc", "0\n", 0o644)
	write("gp_out", "CHANGED: partition resized\n", 0o644)

	stub("findmnt", `case "$*" in *SOURCE*) cat "`+dir+`/source";; *FSTYPE*) cat "`+dir+`/fstype";; esac`)
	stub("lsblk", `echo "lsblk $*" >> "`+dir+`/log"; cat "`+dir+`/pkname"`)
	stub("growpart", `echo "growpart $*" >> "`+dir+`/log"; cat "`+dir+`/gp_out"; exit "$(cat "`+dir+`/gp_rc")"`)
	stub("resize2fs", `echo "resize2fs $*" >> "`+dir+`/log"`)
	stub("btrfs", `echo "btrfs $*" >> "`+dir+`/log"`)

	if part != "" {
		sys := filepath.Join(dir, "sys", part)
		if err := os.MkdirAll(sys, 0o755); err != nil {
			t.Fatal(err)
		}
		write(filepath.Join("sys", part, "partition"), partNum+"\n", 0o644)
	} else if err := os.MkdirAll(filepath.Join(dir, "sys"), 0o755); err != nil {
		t.Fatal(err)
	}
	return e
}

func (e *growEnv) growpart(rc int, out string) {
	os.WriteFile(filepath.Join(e.dir, "gp_rc"), []byte(strconv.Itoa(rc)+"\n"), 0o644)
	os.WriteFile(filepath.Join(e.dir, "gp_out"), []byte(out), 0o644)
}

// run executes growDiskCommand under /bin/sh with only the stubs and
// /usr/bin:/bin on PATH. It returns combined output, the exit error, and the
// stub call log lines.
func (e *growEnv) run(t *testing.T) (string, error, []string) {
	t.Helper()
	cmd := exec.Command("/bin/sh", "-c", growDiskCommand)
	cmd.Env = []string{
		"PATH=" + filepath.Join(e.dir, "bin") + ":/usr/bin:/bin",
		"VMTOOL_SYSBLOCK=" + filepath.Join(e.dir, "sys"),
	}
	out, err := cmd.CombinedOutput()
	logb, _ := os.ReadFile(filepath.Join(e.dir, "log"))
	var lines []string
	for _, l := range strings.Split(strings.TrimSpace(string(logb)), "\n") {
		if l != "" {
			lines = append(lines, l)
		}
	}
	return string(out), err, lines
}

func hasLine(lines []string, want string) bool {
	for _, l := range lines {
		if l == want {
			return true
		}
	}
	return false
}

func TestGrowDiskCommandFindsRootPartition(t *testing.T) {
	cases := []struct {
		name, source, fstype, disk, part, num string
		wantGrow, wantFS                      string
	}{
		{"vda2 ext4", "/dev/vda2", "ext4", "vda", "vda2", "2",
			"growpart /dev/vda 2", "resize2fs /dev/vda2"},
		{"vda1 ext4", "/dev/vda1", "ext4", "vda", "vda1", "1",
			"growpart /dev/vda 1", "resize2fs /dev/vda1"},
		{"btrfs subvol suffix", "/dev/vda2[/@]", "btrfs", "vda", "vda2", "2",
			"growpart /dev/vda 2", "btrfs filesystem resize max /"},
		{"btrfs plain", "/dev/vdb3", "btrfs", "vdb", "vdb3", "3",
			"growpart /dev/vdb 3", "btrfs filesystem resize max /"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			e := newGrowEnv(t, c.source, c.fstype, c.disk, c.part, c.num)
			out, err, log := e.run(t)
			if err != nil {
				t.Fatalf("want success, got %v\n%s", err, out)
			}
			if !hasLine(log, c.wantGrow) {
				t.Errorf("missing %q in log %q", c.wantGrow, log)
			}
			if !hasLine(log, c.wantFS) {
				t.Errorf("missing %q in log %q", c.wantFS, log)
			}
			if c.fstype == "btrfs" {
				for _, l := range log {
					if strings.HasPrefix(l, "resize2fs") {
						t.Errorf("resize2fs ran on btrfs: %q", log)
					}
				}
			}
		})
	}
}

func TestGrowDiskCommandNochangeIsSuccess(t *testing.T) {
	e := newGrowEnv(t, "/dev/vda1", "ext4", "vda", "vda1", "1")
	e.growpart(1, "NOCHANGE: partition 1 is size 100. it cannot be grown\n")
	out, err, log := e.run(t)
	if err != nil {
		t.Fatalf("NOCHANGE must be success, got %v\n%s", err, out)
	}
	if !strings.Contains(out, "NOCHANGE") {
		t.Errorf("growpart output not passed through: %q", out)
	}
	if !hasLine(log, "resize2fs /dev/vda1") {
		t.Errorf("fs step must still run after NOCHANGE: %q", log)
	}
}

func TestGrowDiskCommandGrowpartErrorFails(t *testing.T) {
	e := newGrowEnv(t, "/dev/vda2", "ext4", "vda", "vda2", "2")
	e.growpart(2, "FAILED: sfdisk exploded\n")
	out, err, log := e.run(t)
	if err == nil {
		t.Fatalf("growpart exit 2 must fail the grow\n%s", out)
	}
	if !strings.Contains(out, "FAILED: sfdisk exploded") {
		t.Errorf("growpart output not passed through: %q", out)
	}
	for _, l := range log {
		if strings.HasPrefix(l, "resize2fs") || strings.HasPrefix(l, "btrfs") {
			t.Errorf("fs step ran after growpart failure: %q", log)
		}
	}
}

func TestGrowDiskCommandExit1WithoutNochangeFails(t *testing.T) {
	e := newGrowEnv(t, "/dev/vda2", "ext4", "vda", "vda2", "2")
	e.growpart(1, "FAILED: something else\n")
	if out, err, _ := e.run(t); err == nil {
		t.Fatalf("exit 1 without NOCHANGE must fail\n%s", out)
	}
}

func TestGrowDiskCommandUnresolvableRootFailsClearly(t *testing.T) {
	// LVM: /dev/mapper/... has no sysfs partition entry.
	e := newGrowEnv(t, "/dev/mapper/vg-root", "ext4", "sda", "", "")
	out, err, log := e.run(t)
	if err == nil {
		t.Fatalf("want failure\n%s", out)
	}
	if !strings.Contains(out, "cannot find root partition") {
		t.Errorf("want clear message, got %q", out)
	}
	if hasLine(log, "growpart /dev/sda 0") || len(log) > 1 {
		for _, l := range log {
			if strings.HasPrefix(l, "growpart") {
				t.Errorf("must not guess and run growpart: %q", log)
			}
		}
	}

	// Partition known but no PKNAME (whole-disk filesystem).
	e = newGrowEnv(t, "/dev/vda2", "ext4", "", "vda2", "2")
	out, err, _ = e.run(t)
	if err == nil || !strings.Contains(out, "cannot find root partition") {
		t.Errorf("empty PKNAME must fail clearly: err=%v out=%q", err, out)
	}
}

// newCryptEnv is a guest whose / is a LUKS mapping, /dev/mapper/root, on
// <disk><num>: lsblk answers for the mapping and for the partition, sysfs gives
// the partition's size and dmsetup the mapping's length and data offset, all in
// 512-byte sectors. parent is what the mapping sits on. As in the real tool,
// PKNAME is empty for the mapping itself, and for a partition under a mapping
// the mapping's row comes first; the -s listing has the device, then its parents.
func newCryptEnv(t *testing.T, fstype, parent, partSize, table string) *growEnv {
	t.Helper()
	e := newGrowEnv(t, "/dev/mapper/root[/@]", fstype, "", "vda2", "2")
	stubs := map[string]string{
		"lsblk": `echo "lsblk $*" >> "` + e.dir + `/log"
case "$*" in
*TYPE*/dev/mapper/root) echo crypt;;
"-nrso NAME /dev/mapper/root") echo root; echo ` + parent + `; echo vda;;
*PKNAME*/dev/mapper/root) echo;;
*PKNAME*/dev/vda2) echo vda2; echo vda;;
esac`,
		"dmsetup":    `echo "dmsetup $*" >> "` + e.dir + `/log"; cat "` + e.dir + `/table"`,
		"cryptsetup": `echo "cryptsetup $*" >> "` + e.dir + `/log"`,
	}
	for name, body := range stubs {
		if err := os.WriteFile(filepath.Join(e.dir, "bin", name), []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for name, body := range map[string]string{"table": table, "sys/vda2/size": partSize} {
		if err := os.WriteFile(filepath.Join(e.dir, name), []byte(body+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return e
}

func logHasPrefix(log []string, prefix string) bool {
	for _, l := range log {
		if strings.HasPrefix(l, prefix) {
			return true
		}
	}
	return false
}

// A 1000000-sector partition with a 32768-sector header holds a mapping of
// 967232 sectors.
const (
	cryptFull  = "0 967232 crypt aes-xts-plain64 :64:logon:cryptsetup:x-d0 0 254:2 32768 2 allow_discards sector_size:4096"
	cryptSmall = "0 467232 crypt aes-xts-plain64 :64:logon:cryptsetup:x-d0 0 254:2 32768 2 allow_discards sector_size:4096"
)

func TestGrowDiskCommandEncryptedRootMappingFull(t *testing.T) {
	for _, c := range []struct{ name, fstype, size, wantFS string }{
		{"btrfs", "btrfs", "1000000", "btrfs filesystem resize max /"},
		{"ext4", "ext4", "1000000", "resize2fs /dev/mapper/root"},
		// a mapping of 4096-byte sectors leaves the partition's odd tail unused
		{"unaligned partition", "btrfs", "1000007", "btrfs filesystem resize max /"},
	} {
		for _, gp := range []struct {
			rc  int
			out string
		}{{0, "CHANGED: partition=2\n"}, {1, "NOCHANGE: partition 2 is size 100. it cannot be grown\n"}} {
			t.Run(c.name+" growpart "+strconv.Itoa(gp.rc), func(t *testing.T) {
				e := newCryptEnv(t, c.fstype, "vda2", c.size, cryptFull)
				e.growpart(gp.rc, gp.out)
				out, err, log := e.run(t)
				if err != nil {
					t.Fatalf("want success, got %v\n%s", err, out)
				}
				for _, want := range []string{"growpart /dev/vda 2", c.wantFS} {
					if !hasLine(log, want) {
						t.Errorf("missing %q in log %q", want, log)
					}
				}
			})
		}
	}
}

func TestGrowDiskCommandEncryptedRootWaitsForReboot(t *testing.T) {
	const want = "vmtool grow: the partition /dev/vda2 is grown; the encrypted mapping on it (/dev/mapper/root) fills it at the next boot: reboot the VM"
	for _, gp := range []struct {
		rc  int
		out string
	}{{0, "CHANGED: partition=2\n"}, {1, "NOCHANGE: partition 2 is size 100. it cannot be grown\n"}} {
		e := newCryptEnv(t, "btrfs", "vda2", "1000000", cryptSmall)
		e.growpart(gp.rc, gp.out)
		out, err, log := e.run(t)
		if err == nil {
			t.Fatalf("a mapping smaller than its partition must fail the grow\n%s", out)
		}
		if !hasLine(strings.Split(out, "\n"), want) {
			t.Errorf("want the line %q, got %q", want, out)
		}
		if !hasLine(log, "growpart /dev/vda 2") {
			t.Errorf("the partition was not grown: %q", log)
		}
		if logHasPrefix(log, "btrfs") || logHasPrefix(log, "resize2fs") {
			t.Errorf("fs step ran on a mapping that is not grown: %q", log)
		}
		if logHasPrefix(log, "cryptsetup") {
			t.Errorf("cryptsetup may ask for a passphrase and must not run: %q", log)
		}
	}
}

func TestGrowDiskCommandEncryptedRootFailures(t *testing.T) {
	// LUKS on an LVM volume: the parent is no partition.
	e := newCryptEnv(t, "ext4", "vg-luks", "1000000", cryptFull)
	out, err, log := e.run(t)
	if err == nil || !strings.Contains(out, "cannot find root partition") {
		t.Errorf("LUKS on LVM must fail clearly: err=%v out=%q", err, out)
	}
	if logHasPrefix(log, "growpart") {
		t.Errorf("must not guess and run growpart: %q", log)
	}

	// growpart's own failure is passed on.
	e = newCryptEnv(t, "btrfs", "vda2", "1000000", cryptFull)
	e.growpart(2, "FAILED: sfdisk exploded\n")
	out, err, log = e.run(t)
	if err == nil || !strings.Contains(out, "FAILED: sfdisk exploded") || logHasPrefix(log, "btrfs") {
		t.Errorf("growpart failure must fail the grow: err=%v out=%q log=%q", err, out, log)
	}

	// The mapping's size cannot be read: no claim either way.
	e = newCryptEnv(t, "btrfs", "vda2", "1000000", "")
	out, err, log = e.run(t)
	if err == nil || !strings.Contains(out, "vmtool grow: cannot read the size of the encrypted mapping /dev/mapper/root") || logHasPrefix(log, "btrfs") {
		t.Errorf("unreadable mapping must fail clearly: err=%v out=%q log=%q", err, out, log)
	}
}
