package vmtool

import (
	"errors"
	"fmt"
	"io"
	"strings"

	"libvirt.org/go/libvirt"
)

// ScreenshotMax is the most a screenshot read will keep. A display is a few
// megabytes; anything larger is refused rather than buffered without a bound.
const ScreenshotMax = 32 << 20

// Screenshot is one display of a domain: the bytes libvirt returned and the
// MIME type it reported with them.
type Screenshot struct {
	MIME string
	Data []byte
}

// ScreenshotExt is the file extension for a screenshot MIME type. QEMU's
// screendump is image/x-portable-pixmap. Anything else is .img.
func ScreenshotExt(mime string) string {
	base, _, _ := strings.Cut(mime, ";")
	switch strings.TrimSpace(strings.ToLower(base)) {
	case "image/png":
		return ".png"
	case "image/x-portable-pixmap":
		return ".ppm"
	default:
		return ".img"
	}
}

// IsOperationInvalid reports whether err is libvirt's
// VIR_ERR_OPERATION_INVALID (a shut-off domain, or a screen it does not have).
func IsOperationInvalid(err error) bool {
	return errors.Is(err, libvirt.ERR_OPERATION_INVALID)
}

// Screenshot reads display head screen of domain name. flags are 0, which is
// what libvirt requires. The bytes are the framebuffer as libvirt sends them
// (a PPM from QEMU); nothing converts them.
func (m *Manager) Screenshot(name string, screen uint) (Screenshot, error) {
	dom, err := m.conn.LookupDomainByName(name)
	if err != nil {
		return Screenshot{}, fmt.Errorf("looking up domain %q: %w", name, err)
	}
	defer dom.Free()

	stream, err := m.conn.NewStream(0)
	if err != nil {
		return Screenshot{}, fmt.Errorf("screenshot: %w", err)
	}
	defer stream.Free()

	mime, err := dom.Screenshot(stream, uint32(screen), 0)
	if err != nil {
		_ = stream.Abort()
		return Screenshot{}, fmt.Errorf("screenshot: %w", err)
	}
	data, err := readCapped(streamReader{stream}, ScreenshotMax)
	if err != nil {
		_ = stream.Abort()
		return Screenshot{}, fmt.Errorf("screenshot: %w", err)
	}
	if err := stream.Finish(); err != nil {
		return Screenshot{}, fmt.Errorf("screenshot: %w", err)
	}
	return Screenshot{MIME: mime, Data: data}, nil
}

// streamReader is a libvirt stream as an io.Reader. Recv returns io.EOF when
// the stream has no more bytes.
type streamReader struct{ s *libvirt.Stream }

func (r streamReader) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	return r.s.Recv(p)
}

// readCapped reads r to EOF. More than limit bytes, or no bytes, is an error.
func readCapped(r io.Reader, limit int) ([]byte, error) {
	buf, err := io.ReadAll(io.LimitReader(r, int64(limit)+1))
	if err != nil {
		return nil, err
	}
	if len(buf) > limit {
		return nil, fmt.Errorf("screenshot larger than %d bytes", limit)
	}
	if len(buf) == 0 {
		return nil, errors.New("empty image")
	}
	return buf, nil
}
