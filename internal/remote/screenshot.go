package remote

import (
	"context"
	"fmt"
	"io"
	"net/http"

	"github.com/resurgentech/vmtool/internal/api"
	"github.com/resurgentech/vmtool/internal/app"
	"github.com/resurgentech/vmtool/pkg/vmtool"
)

// Screenshot is optional (app.Shooter), not an app.Manager method.
var _ app.Shooter = (*Manager)(nil)

// Screenshot is getVMScreenshot. The body is the image, not JSON, so this
// does not use send. A body over ScreenshotMax, or an empty one, is refused.
func (m *Manager) Screenshot(name string, screen uint) (vmtool.Screenshot, error) {
	if screen > 31 {
		return vmtool.Screenshot{}, fail(app.KindInvalid, fmt.Errorf("screen %d: want 0 to 31", screen))
	}
	ctx, cancel := context.WithTimeout(context.Background(), m.timeout)
	defer cancel()
	var params *api.GetVMScreenshotParams
	if screen != 0 {
		s := int(screen)
		params = &api.GetVMScreenshotParams{Screen: &s}
	}
	resp, err := m.client.GetVMScreenshot(ctx, m.name, name, params)
	if err != nil {
		return vmtool.Screenshot{}, m.transportErr("screenshot", m.timeout, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		body, rerr := io.ReadAll(io.LimitReader(resp.Body, maxBody))
		if rerr != nil {
			return vmtool.Screenshot{}, m.transportErr("screenshot", m.timeout, rerr)
		}
		return vmtool.Screenshot{}, m.statusErr(resp.StatusCode, body)
	}
	buf, err := io.ReadAll(io.LimitReader(resp.Body, vmtool.ScreenshotMax+1))
	if err != nil {
		return vmtool.Screenshot{}, m.transportErr("screenshot", m.timeout, err)
	}
	if len(buf) > vmtool.ScreenshotMax {
		return vmtool.Screenshot{}, fail(app.KindBadGateway, fmt.Errorf("%s: screenshot larger than %d bytes", m.name, vmtool.ScreenshotMax))
	}
	if len(buf) == 0 {
		return vmtool.Screenshot{}, fail(app.KindBadGateway, fmt.Errorf("%s: screenshot: empty image", m.name))
	}
	return vmtool.Screenshot{MIME: resp.Header.Get("X-Screenshot-Type"), Data: buf}, nil
}
