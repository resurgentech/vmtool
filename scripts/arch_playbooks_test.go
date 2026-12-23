package scripts_test

import (
	"os"
	"os/exec"
	"regexp"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// Structural tests of what the bot, desktop, reset and upgrade playbooks do
// on an Arch guest (os_family Archlinux) and that an Ubuntu guest gets what it
// got before. Nothing here runs ansible.

const (
	installGUIPath     = "../ansible/playbooks/install_gui.yml"
	installGUIArchPath = "../ansible/playbooks/install_gui_arch.yml"
	imageResetArchPath = "../ansible/playbooks/image_reset_arch.yml"
	vmUpgradePath      = "../ansible/playbooks/vm_upgrade.yml"
)

func onePlay(t *testing.T, path string) map[string]any {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var plays []map[string]any
	if err := yaml.Unmarshal(b, &plays); err != nil {
		t.Fatalf("parse %s: %v", path, err)
	}
	if len(plays) != 1 {
		t.Fatalf("%s: want one play, got %d", path, len(plays))
	}
	return plays[0]
}

func playTasks(t *testing.T, path string) []map[string]any {
	t.Helper()
	var out []map[string]any
	for _, it := range anyList(onePlay(t, path)["tasks"]) {
		if m, ok := it.(map[string]any); ok {
			out = append(out, m)
		}
	}
	return out
}

// Each name that differs by family is one play var with both values, chosen
// by the os_family fact.
func TestBotPlaybooksChooseNamesByFamily(t *testing.T) {
	want := map[string]string{
		"ssh_service":       "{{ 'sshd' if ansible_facts['os_family'] == 'Archlinux' else 'ssh' }}",
		"gdm_service":       "{{ 'gdm' if ansible_facts['os_family'] == 'Archlinux' else 'gdm3' }}",
		"gdm_config":        "{{ '/etc/gdm/custom.conf' if ansible_facts['os_family'] == 'Archlinux' else '/etc/gdm3/custom.conf' }}",
		"default_bot_group": "{{ 'wheel' if ansible_facts['os_family'] == 'Archlinux' else 'sudo' }}",
	}
	for _, path := range []string{setupBotPath, rotateBotPath} {
		play := onePlay(t, path)
		if g, ok := play["gather_facts"]; ok && g != true {
			t.Errorf("%s: gather_facts is %v; the names need the os_family fact", path, g)
		}
		vars, _ := play["vars"].(map[string]any)
		for k, w := range want {
			if vars[k] != w {
				t.Errorf("%s: var %s = %v, want %s", path, k, vars[k], w)
			}
		}
	}
}

// No handler or task keeps a fixed ssh or gdm3 unit, path or group.
func TestBotPlaybooksHaveNoFixedFamilyNames(t *testing.T) {
	for path, tasks := range map[string][]botTask{setupBotPath: setupBotTasks(t), rotateBotPath: rotateBotTasks(t)} {
		units := map[string]bool{}
		check := func(name string, m map[string]any) {
			for _, mod := range []string{"systemd", "service", "systemd_service"} {
				if s, ok := m[mod].(map[string]any); ok {
					unit, _ := s["name"].(string)
					units[unit] = true
					if unit == "ssh" || unit == "sshd" || strings.HasPrefix(unit, "gdm") {
						t.Errorf("%s: %q uses the fixed unit %q", path, name, unit)
					}
				}
			}
			b, err := yaml.Marshal(m)
			if err != nil {
				t.Fatal(err)
			}
			if regexp.MustCompile(`/etc/gdm3?/|\bgdm3\b`).Match(b) {
				t.Errorf("%s: %q still names gdm3 or its path:\n%s", path, name, b)
			}
			if sf, ok := m["set_fact"].(map[string]any); ok {
				if l := anyList(sf["bot_groups"]); len(l) > 0 && (len(l) != 1 || l[0] != "{{ default_bot_group }}") {
					t.Errorf("%s: %q sets fixed bot_groups %v", path, name, l)
				}
			}
		}
		for _, h := range anyList(onePlay(t, path)["handlers"]) {
			m, _ := h.(map[string]any)
			name, _ := m["name"].(string)
			check(name, m)
		}
		for _, task := range tasks {
			check(task.name, task.body)
		}
		for _, u := range []string{"{{ ssh_service }}", "{{ gdm_service }}"} {
			if !units[u] {
				t.Errorf("%s: no handler restarts %s", path, u)
			}
		}
		var stat, ini bool
		for _, task := range tasks {
			if s, ok := task.body["stat"].(map[string]any); ok && s["path"] == "{{ gdm_config }}" {
				stat = true
			}
			if s, ok := task.body["ini_file"].(map[string]any); ok && s["path"] == "{{ gdm_config }}" {
				ini = true
			}
		}
		if !stat || !ini {
			t.Errorf("%s: the GDM stat (%v) and autologin (%v) tasks must use {{ gdm_config }}", path, stat, ini)
		}
	}
}

func TestInstallGUIArch(t *testing.T) {
	play := onePlay(t, installGUIArchPath)
	if play["become"] != true {
		t.Error("the play must use become: true")
	}
	tasks := playTasks(t, installGUIArchPath)
	b, err := os.ReadFile(installGUIArchPath)
	if err != nil {
		t.Fatal(err)
	}
	if regexp.MustCompile(`(?m)^\s*(ansible\.builtin\.)?apt:|gdm3`).Match(b) {
		t.Error("install_gui_arch.yml uses apt or gdm3")
	}
	upgrade, install := -1, -1
	copies := map[string]string{}
	masked := map[string]bool{}
	var gdm, display, dconf bool
	for i, m := range tasks {
		if p, ok := m["community.general.pacman"].(map[string]any); ok {
			if p["upgrade"] == true && p["update_cache"] == true {
				upgrade = i
			}
			names := map[string]bool{}
			for _, n := range anyList(p["name"]) {
				s, _ := n.(string)
				names[s] = true
			}
			if names["gnome"] && names["chromium"] {
				install = i
				if p["update_cache"] == true {
					t.Error("the install refreshes the package lists by itself (a partial upgrade)")
				}
			}
		}
		if c, ok := m["copy"].(map[string]any); ok {
			d, _ := c["dest"].(string)
			s, _ := c["content"].(string)
			copies[d] = s
		}
		if s, ok := m["systemd"].(map[string]any); ok {
			if s["name"] == "gdm" && s["enabled"] == true {
				gdm = true
			}
			if s["masked"] == true {
				for _, u := range anyList(m["loop"]) {
					us, _ := u.(string)
					masked[us] = true
				}
			}
		}
		if l, ok := m["lineinfile"].(map[string]any); ok && l["path"] == "/etc/environment" && l["line"] == "DISPLAY=:0" {
			display = true
		}
		if strings.Contains(cmdText(botTask{body: m}), "dconf update") {
			dconf = true
		}
	}
	if upgrade < 0 || install < 0 || upgrade > install {
		t.Errorf("want a full upgrade (task %d) before gnome and chromium (task %d)", upgrade, install)
	}
	if got := copies["/etc/gdm/custom.conf"]; !strings.Contains(got, "[daemon]") || !strings.Contains(got, "AutomaticLoginEnable=True") || !strings.Contains(got, "AutomaticLogin=packer") {
		t.Errorf("/etc/gdm/custom.conf lacks autologin for packer: %q", got)
	}
	if !gdm {
		t.Error("gdm is not enabled")
	}
	if !display {
		t.Error("DISPLAY=:0 is not put in /etc/environment")
	}
	if got := copies["/etc/systemd/system/systemd-networkd-wait-online.service.d/override.conf"]; !strings.Contains(got, "ExecStart=\nExecStart=/usr/lib/systemd/systemd-networkd-wait-online --any --timeout=10\n") {
		t.Errorf("wait-online override: %q", got)
	}
	for _, u := range []string{"sleep.target", "suspend.target", "hibernate.target", "hybrid-sleep.target", "suspend-then-hibernate.target"} {
		if !masked[u] {
			t.Errorf("%s is not masked", u)
		}
	}
	var welcome bool
	for d, s := range copies {
		if strings.HasPrefix(d, "/etc/dconf/db/local.d/") && strings.Contains(s, "welcome-dialog-last-shown-version='") {
			welcome = true
		}
	}
	if !welcome || !dconf || !strings.Contains(copies["/etc/dconf/profile/user"], "system-db:local") {
		t.Errorf("the welcome dialog is not turned off: key %v, dconf update %v, profile %q", welcome, dconf, copies["/etc/dconf/profile/user"])
	}
}

// image_reset_arch.yml: the Arch templates' last provisioner, then the
// shutdown. An empty machine-id is the very last thing before it: systemd
// reads "uninitialized" as a first boot and applies its presets, which on
// Arch turn units off.
func TestImageResetArchCommandsInOrder(t *testing.T) {
	if onePlay(t, imageResetArchPath)["become"] != true {
		t.Error("the play must use become: true")
	}
	tasks := playTasks(t, imageResetArchPath)
	want := archResetCommands
	if len(tasks) != len(want)+1 {
		t.Fatalf("want %d tasks (the commands, then the shutdown), got %d", len(want)+1, len(tasks))
	}
	for i, w := range want {
		if got := cmdText(botTask{body: tasks[i]}); got != w {
			t.Errorf("task %d (%v):\n got  %s\n want %s", i, tasks[i]["name"], got, w)
		}
	}
	last := tasks[len(tasks)-1]
	if c := cmdText(botTask{body: last}); !strings.Contains(c, "poweroff") {
		t.Errorf("last task is not a shutdown: %q", c)
	}
	if n, _ := last["async"].(int); n <= 0 {
		t.Errorf("shutdown async = %v, want > 0", last["async"])
	}
	if p, ok := last["poll"].(int); !ok || p != 0 {
		t.Errorf("shutdown poll = %v, want 0", last["poll"])
	}
}

var archResetCommands = []string{
	"timeout 60 cloud-init status --wait || true",
	"grub-mkconfig -o /boot/grub/grub.cfg",
	"if ! test -e /boot/efi/EFI/BOOT/BOOTX64.EFI; then grub-install --target=x86_64-efi --efi-directory=/boot/efi --removable --no-nvram; fi",
	"systemctl mask tmp.mount",
	"find /var/cache/pacman/pkg -mindepth 1 -delete",
	"rm -rf /etc/pacman.d/gnupg",
	"rm -f /root/.bash_history",
	"sed -i '/^127[.]0[.]1[.]1[[:space:]]/d' /etc/hosts",
	"cloud-init clean --logs",
	"truncate -s 0 /etc/machine-id",
}

// vm_upgrade.yml: apt on the Debian family as before, a full pacman -Syu on
// Arch, never both.
func TestVMUpgradeByFamily(t *testing.T) {
	const debian, arch = "ansible_facts['os_family'] == 'Debian'", "ansible_facts['os_family'] == 'Archlinux'"
	var refresh, aptUpgrade, pacman, message bool
	for _, m := range playTasks(t, vmUpgradePath) {
		whens := whenList(m["when"])
		if len(whens) != 1 {
			t.Errorf("%v: want one family condition, got %q", m["name"], whens)
			continue
		}
		if a, ok := m["apt"].(map[string]any); ok {
			if whens[0] != debian || m["become"] != true {
				t.Errorf("%v: when %q, become %v", m["name"], whens[0], m["become"])
			}
			refresh = refresh || (a["update_cache"] == "yes" && a["cache_valid_time"] == 1)
			aptUpgrade = aptUpgrade || (a["upgrade"] == "yes" && a["force_apt_get"] == "yes")
			continue
		}
		if whens[0] != arch {
			t.Errorf("%v: when %q", m["name"], whens[0])
		}
		if p, ok := m["community.general.pacman"].(map[string]any); ok {
			pacman = p["update_cache"] == true && p["upgrade"] == true && m["become"] == true
		}
		if d, ok := m["debug"].(map[string]any); ok && pacman {
			s, _ := d["msg"].(string)
			message = strings.Contains(s, "kernel") && strings.Contains(s, "reboot")
		}
	}
	if !refresh || !aptUpgrade {
		t.Errorf("the apt tasks changed: refresh %v, upgrade %v", refresh, aptUpgrade)
	}
	if !pacman || !message {
		t.Errorf("Arch: full upgrade %v, then the reboot message %v", pacman, message)
	}
}

// Only when asked for, as TestSetupBotSyntaxCheck. It contacts no host.
func TestArchPlaybooksSyntaxCheck(t *testing.T) {
	if os.Getenv("VMTOOL_TEST_ANSIBLE_SYNTAX") != "1" {
		t.Skip("set VMTOOL_TEST_ANSIBLE_SYNTAX=1 to run ansible-playbook --syntax-check")
	}
	bin, err := exec.LookPath("ansible-playbook")
	if err != nil {
		t.Skip("ansible-playbook not on PATH")
	}
	for _, p := range []string{rotateBotPath, installGUIPath, installGUIArchPath, imageResetArchPath, vmUpgradePath} {
		if out, err := exec.Command(bin, "--syntax-check", "-i", "localhost,", p).CombinedOutput(); err != nil {
			t.Errorf("%s: %v\n%s", p, err, out)
		}
	}
}
