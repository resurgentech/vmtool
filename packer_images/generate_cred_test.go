package packer_images

import (
	"os"
	"strings"
	"testing"
)

// generate writes the image login before it pushes, and the push names that
// directory. This reads the justfile. It does not run packer, vmtool, or
// just generate.
func TestGenerateWritesTheImageLoginBeforeThePush(t *testing.T) {
	b, err := os.ReadFile("justfile")
	if err != nil {
		t.Fatal(err)
	}
	body := recipeBody(string(b), "generate ")
	if body == "" {
		t.Fatal("justfile has no generate recipe")
	}
	for _, want := range []string{
		"password.yml",
		"PKR_VAR_username",
		"PKR_VAR_password",
		".images/",
		"images push",
		"--name",
		".qcow2",
		"--creds",
		"no store in use",
		"falling back to image_dir",
		"VMTOOL_IMAGE_DIR",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("generate recipe lacks %q", want)
		}
	}
	for _, flag := range []string{"--ssh-user", "--ssh-pass", "--ssh-keydir"} {
		if strings.Contains(body, flag) {
			t.Errorf("generate recipe contains %s", flag)
		}
	}
	cred := strings.Index(body, "password.yml")
	push := strings.Index(body, "images push")
	copyAt := strings.Index(body, "VMTOOL_IMAGE_DIR")
	if cred < 0 || push < 0 || copyAt < 0 || cred >= push || push >= copyAt {
		t.Fatalf("order: password.yml at %d, images push at %d, image_dir copy at %d", cred, push, copyAt)
	}
}

// recipeBody is the text of the recipe whose header starts with name,
// from the line after that header to the next unindented line.
func recipeBody(text, name string) string {
	i := strings.Index(text, "\n"+name)
	if i < 0 {
		return ""
	}
	rest := text[i+1:]
	nl := strings.IndexByte(rest, '\n')
	if nl < 0 {
		return ""
	}
	var b strings.Builder
	for _, ln := range strings.Split(rest[nl+1:], "\n") {
		if ln != "" && ln[0] != ' ' && ln[0] != '\t' && ln[0] != '#' {
			break
		}
		b.WriteString(ln)
		b.WriteByte('\n')
	}
	return b.String()
}
