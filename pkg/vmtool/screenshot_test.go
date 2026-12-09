package vmtool

import (
	"errors"
	"io"
	"strings"
	"testing"

	"libvirt.org/go/libvirt"
)

func TestScreenshotExt(t *testing.T) {
	cases := []struct{ mime, ext string }{
		{"image/x-portable-pixmap", ".ppm"},
		{"image/x-portable-pixmap; charset=binary", ".ppm"},
		{"IMAGE/PNG", ".png"},
		{"image/png; charset=binary", ".png"},
		{"", ".img"},
		{"application/octet-stream", ".img"},
	}
	for _, tc := range cases {
		if got := ScreenshotExt(tc.mime); got != tc.ext {
			t.Errorf("ScreenshotExt(%q) = %q, want %q", tc.mime, got, tc.ext)
		}
	}
}

func TestReadCapped(t *testing.T) {
	got, err := readCapped(strings.NewReader("P6"), 8)
	if err != nil || string(got) != "P6" {
		t.Fatalf("read = %q %v", got, err)
	}
	if _, err := readCapped(strings.NewReader(""), 8); err == nil || !strings.Contains(err.Error(), "empty") {
		t.Fatalf("empty: %v", err)
	}
	if _, err := readCapped(strings.NewReader("0123456789"), 4); err == nil || !strings.Contains(err.Error(), "larger than 4") {
		t.Fatalf("over cap: %v", err)
	}
	// A reader that returns a few bytes at a time still fills the buffer.
	got, err = readCapped(&chunkReader{b: []byte("abcdef")}, 8)
	if err != nil || string(got) != "abcdef" {
		t.Fatalf("chunked = %q %v", got, err)
	}
	boom := errors.New("stream broke")
	if _, err := readCapped(errReader{boom}, 8); !errors.Is(err, boom) {
		t.Fatalf("read error: %v", err)
	}
}

func TestIsOperationInvalid(t *testing.T) {
	shut := libvirt.Error{Code: libvirt.ERR_OPERATION_INVALID, Message: "domain is not running"}
	if !IsOperationInvalid(shut) || !IsOperationInvalid(errors.Join(errors.New("screenshot"), shut)) {
		t.Fatal("operation invalid was not recognized")
	}
	if IsOperationInvalid(libvirt.Error{Code: libvirt.ERR_NO_DOMAIN, Message: "no"}) || IsOperationInvalid(nil) {
		t.Fatal("a missing domain is not an invalid operation")
	}
}

// chunkReader returns one byte per Read.
type chunkReader struct{ b []byte }

func (c *chunkReader) Read(p []byte) (int, error) {
	if len(c.b) == 0 {
		return 0, io.EOF
	}
	if len(p) == 0 {
		return 0, nil
	}
	p[0] = c.b[0]
	c.b = c.b[1:]
	return 1, nil
}

type errReader struct{ err error }

func (e errReader) Read([]byte) (int, error) { return 0, e.err }
