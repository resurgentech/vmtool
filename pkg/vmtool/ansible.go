package vmtool

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// extraVarPrefix names the environment variables that carry extra-var values.
const extraVarPrefix = "VMTOOL_VAR_"

var extraVarName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// CheckExtraVars refuses an extra-var name that is not ASCII letters, digits
// and _ (not starting with a digit), and a value with a NUL byte, which an
// environment entry cannot hold. Messages name the variable, never the value.
func CheckExtraVars(extraVars map[string]string) error {
	keys := make([]string, 0, len(extraVars))
	for k := range extraVars {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		if !extraVarName.MatchString(k) {
			return fmt.Errorf("invalid extra-var name %q: use letters, digits and _, not starting with a digit", k)
		}
		if strings.IndexByte(extraVars[k], 0) >= 0 {
			return fmt.Errorf("extra-var %q: value contains a NUL byte", k)
		}
	}
	return nil
}

// extraVarArgs returns, in sorted name order, one "name={{ lookup(...) }}"
// argument per variable. The value is read by ansible from the environment
// (VMTOOL_VAR_<name>); it never appears on the command line.
func extraVarArgs(extraVars map[string]string) []string {
	keys := make([]string, 0, len(extraVars))
	for k := range extraVars {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := make([]string, 0, len(keys))
	for _, k := range keys {
		out = append(out, k+`={{ lookup("ansible.builtin.env", "`+extraVarPrefix+k+`") }}`)
	}
	return out
}

// extraVarEnv is env without any inherited VMTOOL_VAR_* entry, plus one
// VMTOOL_VAR_<name>=<value> per variable.
func extraVarEnv(env []string, extraVars map[string]string) []string {
	out := make([]string, 0, len(env)+len(extraVars))
	for _, e := range env {
		if !strings.HasPrefix(e, extraVarPrefix) {
			out = append(out, e)
		}
	}
	keys := make([]string, 0, len(extraVars))
	for k := range extraVars {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		out = append(out, extraVarPrefix+k+"="+extraVars[k])
	}
	return out
}

// ListPlaybooks returns the names of .yml files in the given directory.
func ListPlaybooks(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, fmt.Errorf("reading playbook directory: %w", err)
	}
	var playbooks []string
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		n := e.Name()
		if strings.HasSuffix(n, ".yml") || strings.HasSuffix(n, ".yaml") {
			playbooks = append(playbooks, e.Name())
		}
	}
	return playbooks, nil
}

// RunPlaybook executes an ansible-playbook against the given inventory file.
// extraVars reach ansible-playbook through its environment (VMTOOL_VAR_<name>),
// read back by one --extra-vars lookup per variable, so no value is in argv.
// A bad name or value is refused before anything starts (CheckExtraVars).
// Returns the combined stdout/stderr output and any error.
// t puts the token in the child's environment for the tunnel's ProxyCommand;
// pass Tunnel{} for a metal machine.
func RunPlaybook(t Tunnel, inventoryPath, playbookPath string, extraVars map[string]string) (string, error) {
	if err := CheckExtraVars(extraVars); err != nil {
		return "", err
	}
	cmd := playbookCmd(t, inventoryPath, playbookPath, extraVars)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return string(out), fmt.Errorf("running playbook %s: %w", filepath.Base(playbookPath), err)
	}
	return string(out), nil
}

func playbookCmd(t Tunnel, inventoryPath, playbookPath string, extraVars map[string]string) *exec.Cmd {
	args := []string{"--inventory", inventoryPath, playbookPath}
	for _, kv := range extraVarArgs(extraVars) {
		args = append(args, "--extra-vars", kv)
	}
	// A refusal under go test is in cmd.Err; CombinedOutput returns it.
	cmd, _ := command("ansible-playbook", args...)
	cmd.Env = extraVarEnv(ansibleEnv(t), extraVars)
	return cmd
}

// RunCommand runs an ad-hoc ansible command on all hosts in the inventory.
// Returns the combined output and any error.
func RunCommand(t Tunnel, inventoryPath, command string) (string, error) {
	cmd := adhocCmd(t, inventoryPath, command)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return string(out), fmt.Errorf("running command: %w", err)
	}
	return string(out), nil
}

func adhocCmd(t Tunnel, inventoryPath, shellCmd string) *exec.Cmd {
	cmd, _ := command("ansible", "all",
		"--inventory", inventoryPath,
		"--become",
		"--module-name", "shell",
		"--args", shellCmd,
	)
	cmd.Env = ansibleEnv(t)
	return cmd
}

func ansibleEnv(t Tunnel) []string {
	return t.Environ(append(os.Environ(),
		"ANSIBLE_HOST_KEY_CHECKING=False",
		"ANSIBLE_SSH_ARGS=-o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null -o LogLevel=ERROR",
	))
}

// growDiskCommand runs in the guest under /bin/sh (ansible's shell module,
// with --become, so as root). It finds the root partition instead of assuming
// one: the source from `findmnt -n -o SOURCE /` (a btrfs "[/subvol]" suffix
// stripped), its number from <sysblock>/<part>/partition, its disk from
// `lsblk -no PKNAME`. If any of that cannot be resolved (LVM, a whole-disk
// filesystem) it fails with a message rather than guessing.
//
// When the source is an encrypted mapping (lsblk TYPE crypt) the partition is
// the one under it and the disk the one under that: lines 2 and 3 of `lsblk -s`
// (PKNAME is empty for a mapping asked for by name, and its rows are out of
// order for a partition that holds one). Growing the mapping needs its passphrase, so this never
// tries: after growpart it compares the mapping's length plus its data offset
// (`dmsetup table`, 512-byte sectors) with the partition's size. A mapping that
// fills the partition, but for less than one 4096-byte sector, gets the
// filesystem step; a smaller one fails with a line that says to reboot, since
// the next unlock maps the whole partition. Those lines go to stdout: ansible
// prints stderr right after it, on growpart's line.
//
// growpart's output is always printed. Exit 1 with NOCHANGE in the output
// means the partition is already full size (cloud-init got there first) and is
// success; any other nonzero exit fails. The filesystem step then runs either
// way: resize2fs only handles ext2/3/4, btrfs is resized online through its
// mount point, and both are no-ops on a full filesystem.
//
// <sysblock> is ${VMTOOL_SYSBLOCK:-/sys/class/block}; the variable exists so
// tests can point it at a temp dir and is never set in the guest.
const growDiskCommand = `src=$(findmnt -n -o SOURCE /); src=${src%%\[*}; part=${src##*/}; ` +
	`sb=${VMTOOL_SYSBLOCK:-/sys/class/block}; ` +
	`dev=$src; crypt=; ` +
	`if [ ! -e "$sb/$part/partition" ] && [ "$(lsblk -dno TYPE "$src" 2>/dev/null)" = crypt ]; then ` +
	`crypt=$src; up=$(lsblk -nrso NAME "$src" 2>/dev/null); ` +
	`part=$(printf '%s\n' "$up" | sed -n 2p); disk=$(printf '%s\n' "$up" | sed -n 3p); dev=/dev/$part; ` +
	`else disk=$(lsblk -no PKNAME "$src" 2>/dev/null | head -n 1); fi; ` +
	`num=$(cat "$sb/$part/partition" 2>/dev/null); ` +
	`if [ -z "$part" ] || [ -z "$num" ] || [ -z "$disk" ]; then ` +
	`echo "vmtool grow: cannot find root partition (findmnt source: '$src')" >&2; exit 1; fi; ` +
	`out=$(growpart "/dev/$disk" "$num" 2>&1); rc=$?; printf '%s\n' "$out"; ` +
	`if [ "$rc" -ne 0 ]; then case "$out" in ` +
	`*NOCHANGE*) [ "$rc" -eq 1 ] || exit "$rc" ;; *) exit "$rc" ;; esac; fi; ` +
	`if [ -n "$crypt" ]; then ` +
	`size=$(cat "$sb/$part/size" 2>/dev/null); set -- $(dmsetup table "$crypt" 2>/dev/null); ` +
	`if [ -z "$size" ] || [ "$3" != crypt ] || [ -z "$8" ]; then ` +
	`echo "vmtool grow: cannot read the size of the encrypted mapping $crypt"; exit 1; fi; ` +
	`if [ $((size - $8 - $2)) -ge 8 ]; then ` +
	`echo "vmtool grow: the partition $dev is grown; the encrypted mapping on it ($crypt) fills it at the next boot: reboot the VM"; exit 1; fi; fi; ` +
	`case "$(findmnt -n -o FSTYPE /)" in ` +
	`btrfs) btrfs filesystem resize max / ;; ` +
	`*) resize2fs "$src" ;; esac`

// GrowDisk expands the root partition and filesystem to fill the disk. The
// root partition is found in the guest (see growDiskCommand); ext4 and btrfs
// are handled, and a partition that is already full size is success. An
// encrypted root whose mapping needs a reboot to grow is an error that says so.
// It returns ansible's combined output, on failure too, so the caller can
// show why. Callers do not retry it blindly.
func GrowDisk(t Tunnel, inventoryPath string) (string, error) {
	out, err := RunCommand(t, inventoryPath, growDiskCommand)
	if err != nil {
		return out, fmt.Errorf("growing disk: %w", err)
	}
	return out, nil
}
