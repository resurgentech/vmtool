package cli

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/spf13/cobra"
	"golang.org/x/sys/unix"

	"github.com/resurgentech/vmtool/internal/app"
)

// imageCredFlags are the mutually exclusive ways to name an image login.
// --creds is the whole record. The ssh flags are the other form.
type imageCredFlags struct {
	creds, user, pass, keydir string
}

func (f *imageCredFlags) add(cmd *cobra.Command) {
	cmd.Flags().StringVar(&f.creds, "creds", "", "credential directory (password.yml and an optional key pair)")
	cmd.Flags().StringVar(&f.user, "ssh-user", "", "image login username; requires --ssh-pass")
	cmd.Flags().StringVar(&f.pass, "ssh-pass", "", "image login password; requires --ssh-user")
	cmd.Flags().StringVar(&f.keydir, "ssh-keydir", "", "directory holding id_ed25519 and id_ed25519.pub; requires --ssh-user and --ssh-pass")
}

// input reads the flags. --creds together with any --ssh-* flag is a usage
// error, before a directory is opened. It does not prompt.
func (f *imageCredFlags) input(cmd *cobra.Command) (app.ImageCredInput, error) {
	in := app.ImageCredInput{
		CredsDir: f.creds,
		User:     f.user,
		Pass:     f.pass,
		KeyDir:   f.keydir,
		CredsSet: cmd.Flags().Changed("creds"),
		UserSet:  cmd.Flags().Changed("ssh-user"),
		PassSet:  cmd.Flags().Changed("ssh-pass"),
		KeySet:   cmd.Flags().Changed("ssh-keydir"),
	}
	if in.CredsSet && (in.UserSet || in.PassSet || in.KeySet) {
		op := strings.TrimPrefix(cmd.CommandPath(), cmd.Root().Name()+" ")
		return app.ImageCredInput{}, usageError(fmt.Errorf("%s: --creds cannot be combined with --ssh-user, --ssh-pass, or --ssh-keydir", op))
	}
	return in, nil
}

// resolve reads the flags and, on a terminal with nothing supplied, prompts.
// The password is masked and each value is typed twice.
func (f *imageCredFlags) resolve(cmd *cobra.Command) (app.ImageCredInput, error) {
	in, err := f.input(cmd)
	if err != nil {
		return app.ImageCredInput{}, err
	}
	return promptIfTTY(cmd, in)
}

// promptIfTTY prompts when in still needs a login and stdin is a terminal.
// A non-terminal returns in unchanged so the app can refuse it.
func promptIfTTY(cmd *cobra.Command, in app.ImageCredInput) (app.ImageCredInput, error) {
	if !in.NeedsPrompt() {
		return in, nil
	}
	fd := int(os.Stdin.Fd())
	if _, err := unix.IoctlGetTermios(fd, unix.TCGETS); err != nil {
		return in, nil
	}
	user, pass, err := promptImageLogin(cmd.ErrOrStderr(), os.Stdin, fd)
	if err != nil {
		return app.ImageCredInput{}, err
	}
	in.User, in.Pass = user, pass
	in.UserSet, in.PassSet = true, true
	return in, nil
}

// promptImageLogin asks for the user and the password, each twice. A mismatch
// refuses. The password is not echoed. Nothing here retries.
func promptImageLogin(w io.Writer, r io.Reader, fd int) (string, string, error) {
	br := bufio.NewReader(r)
	user, err := promptLine(w, br, "Username: ")
	if err != nil {
		return "", "", err
	}
	again, err := promptLine(w, br, "Username again: ")
	if err != nil {
		return "", "", err
	}
	if user != again || user == "" {
		return "", "", errors.New("username does not match")
	}
	pass, err := promptSecret(w, br, fd, "Password: ")
	if err != nil {
		return "", "", err
	}
	pass2, err := promptSecret(w, br, fd, "Password again: ")
	if err != nil {
		return "", "", err
	}
	if pass != pass2 || pass == "" {
		return "", "", errors.New("password does not match")
	}
	return user, pass, nil
}

func promptLine(w io.Writer, br *bufio.Reader, label string) (string, error) {
	fmt.Fprint(w, label)
	line, err := br.ReadString('\n')
	if err != nil && line == "" {
		return "", err
	}
	return strings.TrimRight(line, "\r\n"), nil
}

func promptSecret(w io.Writer, br *bufio.Reader, fd int, label string) (string, error) {
	old, err := unix.IoctlGetTermios(fd, unix.TCGETS)
	if err != nil {
		return "", err
	}
	next := *old
	next.Lflag &^= unix.ECHO
	if err := unix.IoctlSetTermios(fd, unix.TCSETS, &next); err != nil {
		return "", err
	}
	fmt.Fprint(w, label)
	line, rerr := br.ReadString('\n')
	_ = unix.IoctlSetTermios(fd, unix.TCSETS, old)
	fmt.Fprintln(w)
	if rerr != nil && line == "" {
		return "", rerr
	}
	return strings.TrimRight(line, "\r\n"), nil
}
