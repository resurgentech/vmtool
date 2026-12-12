package scripts_test

import (
	"os"
	"regexp"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

const rotateBotPath = "../ansible/playbooks/rotate_bot.yml"

func rotateBotTasks(t *testing.T) []botTask {
	t.Helper()
	b, err := os.ReadFile(rotateBotPath)
	if err != nil {
		t.Fatal(err)
	}
	var plays []map[string]any
	if err := yaml.Unmarshal(b, &plays); err != nil {
		t.Fatalf("parse %s: %v", rotateBotPath, err)
	}
	if len(plays) != 1 {
		t.Fatalf("want one play, got %d", len(plays))
	}
	tasks, _ := plays[0]["tasks"].([]any)
	var out []botTask
	var walk func(list []any, whens []string)
	walk = func(list []any, whens []string) {
		for _, it := range list {
			m, ok := it.(map[string]any)
			if !ok {
				continue
			}
			w := append(append([]string{}, whens...), whenList(m["when"])...)
			name, _ := m["name"].(string)
			if blk, ok := m["block"].([]any); ok {
				walk(blk, w)
				if r, ok := m["rescue"].([]any); ok {
					walk(r, w)
				}
				continue
			}
			out = append(out, botTask{index: len(out), name: name, body: m, whens: w})
		}
	}
	walk(tasks, nil)
	return out
}

func TestRotateBotHeaderSaysItAlwaysReplacesTheLogin(t *testing.T) {
	b, err := os.ReadFile(rotateBotPath)
	if err != nil {
		t.Fatal(err)
	}
	text := string(b)
	head := text
	if i := strings.Index(text, "\ntasks:"); i >= 0 {
		head = text[:i]
	}
	for _, phrase := range []string{
		"always replaces bot's password and key pair",
		"when bot already exists and already has a password or a key",
		"setup_bot.yml is the one that leaves an existing login alone",
		"id_ed25519.rotate",
		"copied onto id_ed25519 only after the new key has logged in",
	} {
		if !strings.Contains(head, phrase) {
			t.Errorf("leading comments omit %q", phrase)
		}
	}
}

func TestRotateBotAlwaysGeneratesANewPassword(t *testing.T) {
	var generated bool
	for _, task := range rotateBotTasks(t) {
		sf, ok := task.body["set_fact"].(map[string]any)
		if !ok {
			continue
		}
		pw, ok := sf["bot_password"].(string)
		if !ok {
			continue
		}
		if strings.Contains(pw, "parsed_creds") || strings.Contains(pw, "password.yml") {
			t.Errorf("%q sets bot_password from a stored file: %q", task.name, pw)
		}
		if strings.Contains(pw, "lookup('password'") {
			generated = true
			for _, w := range task.whens {
				if strings.Contains(w, "pwfile") || strings.Contains(w, "stat.exists") {
					t.Errorf("%q generates a password only when the file is absent: %q", task.name, w)
				}
			}
		}
		if slurp, ok := task.body["slurp"].(map[string]any); ok {
			src, _ := slurp["src"].(string)
			if strings.Contains(src, "password.yml") {
				t.Errorf("%q slurps password.yml", task.name)
			}
		}
	}
	for _, task := range rotateBotTasks(t) {
		slurp, ok := task.body["slurp"].(map[string]any)
		if !ok {
			continue
		}
		src, _ := slurp["src"].(string)
		if strings.Contains(src, "password.yml") {
			t.Errorf("%q slurps password.yml", task.name)
		}
	}
	if !generated {
		t.Fatal("no set_fact generates bot_password with lookup('password'")
	}
}

func TestRotateBotKeygenUsesTheStagingFile(t *testing.T) {
	var found bool
	for _, task := range rotateBotTasks(t) {
		cmd, _ := task.body["command"].(string)
		if !strings.Contains(cmd, "ssh-keygen") {
			continue
		}
		found = true
		if _, ok := task.body["creates"]; ok {
			t.Errorf("%q has creates:", task.name)
		}
		if args, ok := task.body["args"].(map[string]any); ok {
			if _, ok := args["creates"]; ok {
				t.Errorf("%q args.creates is set", task.name)
			}
		}
		if !strings.Contains(cmd, "id_ed25519.rotate") {
			t.Errorf("%q -f path is not the staging key: %q", task.name, cmd)
		}
		if regexp.MustCompile(`-f \{\{ machines_dir \}\}/id_ed25519(?:\s|$)`).MatchString(cmd) {
			t.Errorf("%q points ssh-keygen at the live id_ed25519: %q", task.name, cmd)
		}
	}
	if !found {
		t.Fatal("no ssh-keygen task")
	}
}

func TestRotateBotSetsThePasswordUnconditionally(t *testing.T) {
	var found bool
	for _, task := range rotateBotTasks(t) {
		user, ok := task.body["user"].(map[string]any)
		if !ok {
			continue
		}
		if _, ok := user["password"]; !ok {
			continue
		}
		found = true
		for _, w := range task.whens {
			if strings.Contains(w, "dest_id") || strings.Contains(w, "pwfile") {
				t.Errorf("%q sets the password only for a new user or a missing file: %q", task.name, w)
			}
		}
	}
	if !found {
		t.Fatal("no user task sets password")
	}
}

func TestRotateBotPublishesTheLoginOnlyAfterTheNewKeyWorks(t *testing.T) {
	tasks := rotateBotTasks(t)
	reset := -1
	liveKey := -1
	passwordFile := -1
	exclusive := -1
	for _, task := range tasks {
		if task.body["meta"] == "reset_connection" {
			reset = task.index
		}
		if cp, ok := task.body["copy"].(map[string]any); ok {
			dest, _ := cp["dest"].(string)
			switch dest {
			case "{{ machines_dir }}/id_ed25519":
				liveKey = task.index
			case "{{ machines_dir }}/password.yml":
				passwordFile = task.index
			}
		}
		if ak, ok := task.body["authorized_key"].(map[string]any); ok && ak["exclusive"] == true {
			exclusive = task.index
		}
	}
	if reset < 0 {
		t.Fatal("no reset_connection")
	}
	if liveKey < 0 || liveKey < reset {
		t.Errorf("live id_ed25519 write (task %d) must follow reset_connection (task %d)", liveKey, reset)
	}
	if passwordFile < 0 || passwordFile < reset {
		t.Errorf("password.yml write (task %d) must follow reset_connection (task %d)", passwordFile, reset)
	}
	if exclusive < 0 || exclusive < liveKey {
		t.Errorf("exclusive authorized_key (task %d) must follow the live key copy (task %d)", exclusive, liveKey)
	}
}

func TestRotateBotReconnectProvesTheStagingKey(t *testing.T) {
	var found bool
	for _, task := range rotateBotTasks(t) {
		sf, ok := task.body["set_fact"].(map[string]any)
		if !ok || sf["ansible_user"] != "bot" {
			continue
		}
		found = true
		key, _ := sf["ansible_ssh_private_key_file"].(string)
		if !strings.Contains(key, "id_ed25519.rotate") {
			t.Errorf("%q does not use the staging private key: %q", task.name, key)
		}
		args, _ := sf["ansible_ssh_common_args"].(string)
		if !regexp.MustCompile(`\{\{[^}]*\bansible_ssh_common_args\b[^}]*\}\}`).MatchString(args) {
			t.Errorf("%q: ansible_ssh_common_args must read the existing value inside {{ }}, got %q", task.name, args)
		}
		if !strings.Contains(args, "IdentitiesOnly=yes") {
			t.Errorf("%q: ansible_ssh_common_args lacks IdentitiesOnly=yes: %q", task.name, args)
		}
		for _, w := range task.whens {
			if strings.Contains(w, "ansible_user") || strings.Contains(w, "ansible_ssh_user") {
				t.Errorf("%q is skipped when the user is already bot: %q", task.name, w)
			}
		}
	}
	if !found {
		t.Fatal("no set_fact sets ansible_user: bot")
	}
}

func TestRotateBotVMDropInSortsFirst(t *testing.T) {
	var dests []string
	for _, task := range rotateBotTasks(t) {
		cp, ok := task.body["copy"].(map[string]any)
		if !ok || !onlyForVM(task.whens) || !runsForVM(task.whens) {
			continue
		}
		content, _ := cp["content"].(string)
		if !regexp.MustCompile(`(?im)^\s*PasswordAuthentication no\s*$`).MatchString(content) {
			continue
		}
		dest, _ := cp["dest"].(string)
		dests = append(dests, dest)
	}
	if len(dests) != 1 {
		t.Fatalf("want one VM sshd drop-in that sets PasswordAuthentication no, got %q", dests)
	}
	base := dests[0][strings.LastIndex(dests[0], "/")+1:]
	if !strings.HasPrefix(dests[0], "/etc/ssh/sshd_config.d/") || !(base < "50-cloud-init.conf") {
		t.Errorf("VM drop-in %q must be in /etc/ssh/sshd_config.d/ and sort before 50-cloud-init.conf", dests[0])
	}
}

func TestRotateBotChecksVMPasswordLoginBeforeRemovingPacker(t *testing.T) {
	tasks := rotateBotTasks(t)
	removePacker := -1
	for _, task := range tasks {
		if task.name == "Remove packer user" {
			removePacker = task.index
		}
	}
	if removePacker < 0 {
		t.Fatal(`no task "Remove packer user"`)
	}
	check := -1
	for _, task := range tasks {
		a, ok := task.body["assert"].(map[string]any)
		if !ok || !runsForVM(task.whens) {
			continue
		}
		that, _ := a["that"].([]any)
		var pw, kbd bool
		for _, c := range that {
			s, _ := c.(string)
			pw = pw || strings.Contains(strings.ToLower(s), "passwordauthentication no")
			kbd = kbd || strings.Contains(strings.ToLower(s), "kbdinteractiveauthentication no")
		}
		if pw && kbd {
			check = task.index
			break
		}
	}
	if check < 0 {
		t.Fatal("no assert of passwordauthentication no and kbdinteractiveauthentication no runs for vmtool_kind == 'vm'")
	}
	if check > removePacker {
		t.Errorf("the VM password-login check (task %d) must come before Remove packer user (task %d)", check, removePacker)
	}
}

// vmtool runs Ansible with no ssh connection reuse (ansibleEnv sets
// ANSIBLE_SSH_ARGS), so every task opens a new connection and reads the key
// file again. The tasks after the staging files are deleted must therefore
// log in with the live key.
func TestRotateBotUsesTheLiveKeyOnceTheStagingFilesAreGone(t *testing.T) {
	tasks := rotateBotTasks(t)
	reset, liveKey, removed := -1, -1, -1
	for _, task := range tasks {
		if task.body["meta"] == "reset_connection" {
			reset = task.index
		}
		if cp, ok := task.body["copy"].(map[string]any); ok && cp["dest"] == "{{ machines_dir }}/id_ed25519" {
			liveKey = task.index
		}
		if f, ok := task.body["file"].(map[string]any); ok && f["state"] == "absent" && reset >= 0 {
			for _, it := range anyList(task.body["loop"]) {
				if s, _ := it.(string); strings.HasSuffix(s, "/id_ed25519.rotate") {
					removed = task.index
				}
			}
		}
	}
	if reset < 0 || liveKey < 0 || removed < 0 {
		t.Fatalf("reset_connection %d, live key copy %d, staging removal after the reset %d: all three are needed", reset, liveKey, removed)
	}
	key, at := "", -1
	for _, task := range tasks[:removed] {
		sf, ok := task.body["set_fact"].(map[string]any)
		if !ok {
			continue
		}
		if k, ok := sf["ansible_ssh_private_key_file"].(string); ok {
			key, at = k, task.index
		}
	}
	if key != "{{ machines_dir }}/id_ed25519" {
		t.Errorf("when the staging files are deleted (task %d) the play's key is %q; it must be the live {{ machines_dir }}/id_ed25519", removed, key)
	}
	if at < liveKey {
		t.Errorf("the switch to the live key (task %d) must follow the live key copy (task %d)", at, liveKey)
	}
	var guestTaskAfter bool
	for _, task := range tasks[removed+1:] {
		if task.body["delegate_to"] != "localhost" && task.body["meta"] == nil && task.body["set_fact"] == nil && task.body["debug"] == nil {
			guestTaskAfter = true
		}
	}
	if !guestTaskAfter {
		t.Error("no task reaches the guest after the staging files are deleted; this test no longer checks anything")
	}
}

func anyList(v any) []any {
	l, _ := v.([]any)
	return l
}
