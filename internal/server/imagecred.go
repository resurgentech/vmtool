package server

import (
	"context"
	"errors"

	"github.com/resurgentech/vmtool/internal/api"
	"github.com/resurgentech/vmtool/internal/app"
	"github.com/resurgentech/vmtool/pkg/vmtool"
)

// PutImageCredential records the login images creds records. It does not
// upload bytes and it does not open libvirt. A missing or invalid body is
// 400. The 204 does not echo the secret.
func (h *handlers) PutImageCredential(ctx context.Context, req api.PutImageCredentialRequestObject) (api.PutImageCredentialResponseObject, error) {
	if _, err := vmtool.ImageCredDir(req.Name); err != nil {
		return api.PutImageCredential400JSONResponse{ErrorJSONResponse: api.ErrorJSONResponse{Code: statusCode(400), Error: err.Error()}}, nil
	}
	c, err := imageCredential(req.Body)
	if err != nil {
		return api.PutImageCredential400JSONResponse{ErrorJSONResponse: api.ErrorJSONResponse{Code: statusCode(400), Error: err.Error()}}, nil
	}
	if err := h.svcFor(ctx).WriteImageCredential(ctx, req.Name, c); err != nil {
		if kindOf(err) == app.KindInvalid {
			return api.PutImageCredential400JSONResponse{ErrorJSONResponse: api.ErrorJSONResponse(apiErr(err))}, nil
		}
		return nil, err
	}
	return api.PutImageCredential204Response{}, nil
}

// imageCredInput is a workstation save's reading of an optional credential
// object. NoEnv is set so the server's environment is not a source. A
// non-nil object that breaks a field rule is an error that names the field
// and does not include a value. A nil object is no source.
func imageCredInput(c *api.ImageCredentialInput) (app.ImageCredInput, error) {
	in := app.ImageCredInput{NoEnv: true}
	if c == nil {
		return in, nil
	}
	rec, err := imageCredential(c)
	if err != nil {
		return app.ImageCredInput{}, err
	}
	in.Inline = rec
	in.InlineSet = true
	return in, nil
}

// imageCredential checks the body. username and password are both non-empty.
// The two keys are both present and non-empty, both absent, or both empty
// (a password-only record). A half pair is refused. The error names the
// field and never includes a value.
func imageCredential(c *api.ImageCredentialInput) (vmtool.ImageCredential, error) {
	if c == nil {
		return vmtool.ImageCredential{}, errors.New("request body required")
	}
	if c.Username == "" {
		return vmtool.ImageCredential{}, errors.New("username is empty")
	}
	if c.Password == "" {
		return vmtool.ImageCredential{}, errors.New("password is empty")
	}
	var priv, pub string
	switch {
	case c.PrivateKey == nil && c.PublicKey == nil:
	case c.PrivateKey != nil && c.PublicKey != nil && *c.PrivateKey != "" && *c.PublicKey != "":
		priv, pub = *c.PrivateKey, *c.PublicKey
	case c.PrivateKey != nil && c.PublicKey != nil && *c.PrivateKey == "" && *c.PublicKey == "":
	default:
		return vmtool.ImageCredential{}, errors.New("private_key and public_key must both be present or both be absent")
	}
	return vmtool.ImageCredential{Username: c.Username, Password: c.Password, PrivateKey: priv, PublicKey: pub}, nil
}
