package app

import (
	"context"
	"errors"
	"fmt"

	"github.com/resurgentech/vmtool/pkg/vmtool"
)

// maxScreenshotScreen is the highest display head the API accepts. A vmtool
// domain has one head; libvirt numbers them from 0.
const maxScreenshotScreen = 31

// Shooter is the optional screenshot capability of a Manager. It is not part
// of Manager: a fake or a daemon that predates it has none, and pool wrappers
// stay out of the way by unwrapping to the Manager that has it.
type Shooter interface {
	Screenshot(name string, screen uint) (vmtool.Screenshot, error)
}

// *vmtool.Manager is the local shooter. Checked here so a signature change
// fails the build; nothing opens a connection.
var _ Shooter = (*vmtool.Manager)(nil)

// AsShooter finds the Shooter capability of m or of a Manager it wraps.
func AsShooter(m Manager) (Shooter, bool) {
	for m != nil {
		if s, ok := m.(Shooter); ok {
			return s, true
		}
		u, ok := m.(Unwrapper)
		if !ok {
			return nil, false
		}
		m = u.Unwrap()
	}
	return nil, false
}

// Screenshot reads display head screen of name. A Manager with no Shooter
// fails here. libvirt's VIR_ERR_OPERATION_INVALID (the domain is shut off, or
// the head does not exist) is a conflict; a missing domain is not found.
func (s *Service) Screenshot(_ context.Context, m Manager, name string, screen uint) (vmtool.Screenshot, error) {
	if screen > maxScreenshotScreen {
		return vmtool.Screenshot{}, invalid("screenshot", fmt.Errorf("screen %d: want 0 to %d", screen, maxScreenshotScreen))
	}
	sh, ok := AsShooter(m)
	if !ok {
		return vmtool.Screenshot{}, &Error{Kind: KindInternal, Op: "screenshot", Err: errors.New("this host does not serve screenshots")}
	}
	shot, err := sh.Screenshot(name, screen)
	if err != nil {
		if vmtool.IsOperationInvalid(err) {
			return vmtool.Screenshot{}, conflict("screenshot", err)
		}
		return vmtool.Screenshot{}, wrap("screenshot", err)
	}
	return shot, nil
}
