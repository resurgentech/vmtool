package cli

import (
	"io"
	"strings"
	"testing"

	"github.com/creack/pty"

	"github.com/resurgentech/vmtool/internal/config"
)

func TestImageCredsCombinedFlagsAreUsage(t *testing.T) {
	t.Setenv(config.TokenEnv, gateToken)
	dir := writeWorkdir(t, goodConfig(), "")
	r := runContract(t, dir, "vmtool images creds", "images", "creds", "ubuntu2404", "--creds", t.TempDir(), "--ssh-user", "bot")
	if r.code != 2 || !strings.Contains(r.errOut, "images creds: --creds cannot be combined with --ssh-user, --ssh-pass, or --ssh-keydir") {
		t.Fatalf("exit %d stderr %q", r.code, r.errOut)
	}
}

func TestPromptImageLoginMismatch(t *testing.T) {
	ptmx, tty, err := pty.Open()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ptmx.Close(); tty.Close() })
	go func() { _, _ = io.WriteString(ptmx, "bot\nbot\none\nother\n") }()
	_, _, err = promptImageLogin(io.Discard, tty, int(tty.Fd()))
	if err == nil || err.Error() != "password does not match" || strings.Contains(err.Error(), "other") {
		t.Fatal(err)
	}
}
