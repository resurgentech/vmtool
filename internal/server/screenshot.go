package server

import (
	"bytes"
	"context"
	"fmt"

	"github.com/resurgentech/vmtool/internal/api"
	"github.com/resurgentech/vmtool/internal/app"
	"github.com/resurgentech/vmtool/pkg/vmtool"
)

func (h *handlers) GetVMScreenshot(ctx context.Context, req api.GetVMScreenshotRequestObject) (api.GetVMScreenshotResponseObject, error) {
	screen, bad := screenshotScreen(req.Params.Screen)
	if bad != nil {
		return api.GetVMScreenshot400JSONResponse{ErrorJSONResponse: api.ErrorJSONResponse(apiErr(bad))}, nil
	}
	v, err := h.withManager(ctx, req.Host, func(m app.Manager) (any, error) {
		return h.svc.Screenshot(ctx, m, req.Name, screen)
	})
	if err != nil {
		switch kindOf(err) {
		case app.KindInvalid:
			return api.GetVMScreenshot400JSONResponse{ErrorJSONResponse: api.ErrorJSONResponse(apiErr(err))}, nil
		case app.KindNotFound:
			return api.GetVMScreenshot404JSONResponse(apiErr(err)), nil
		case app.KindConflict:
			return api.GetVMScreenshot409JSONResponse(apiErr(err)), nil
		}
		return nil, err
	}
	shot := v.(vmtool.Screenshot)
	n := int64(len(shot.Data))
	return api.GetVMScreenshot200ApplicationoctetStreamResponse{
		Body:          bytes.NewReader(shot.Data),
		ContentLength: n,
		Headers: api.GetVMScreenshot200ResponseHeaders{
			ContentLength:   n,
			XScreenshotType: shot.MIME,
		},
	}, nil
}

// screenshotScreen is the display head from the query. Nil is head 0. A
// negative head or one past 31 is refused before a host is opened.
func screenshotScreen(p *int) (uint, error) {
	if p == nil {
		return 0, nil
	}
	if *p < 0 || *p > 31 {
		return 0, &app.Error{Kind: app.KindInvalid, Op: "screenshot", Err: fmt.Errorf("screen %d: want 0 to 31", *p)}
	}
	return uint(*p), nil
}
