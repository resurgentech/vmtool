package server

import (
	"context"
	"log/slog"

	"github.com/resurgentech/vmtool/internal/app"
	"github.com/resurgentech/vmtool/internal/buildinfo"
	"github.com/resurgentech/vmtool/internal/config"
	"github.com/resurgentech/vmtool/internal/hosts"
	"github.com/resurgentech/vmtool/internal/storeclient"
)

// Kicker is what the request log kicks after an inventory change (a VM's or
// a template's): the inventory reporter, whose Kick never blocks.
type Kicker interface{ Kick() }

// vmChangeOps are the operations whose success changes the host's inventory
// in the store: what a VM looks like (state, disks, autostart, existence) or
// which templates the host has. A comment is not one: it is written to the
// store by the workstation, not by the host. The server kicks the reporter
// after a 2xx answer of one of them. Every operation of vmtool.yaml is here
// or in noVMChange (inventory_test.go), so a new route cannot be forgotten.
var vmChangeOps = map[string]bool{
	"defineVM": true, "deleteVMDefinition": true, "deleteVM": true,
	"startVM": true, "stopVM": true, "resumeVM": true, "poweroffVM": true, "rebootVM": true,
	"setAutostart": true, "addDisk": true, "migrateDisk": true, "resizeVMVolume": true, "resizeVolume": true,
	// a card on a vmtool network is in the VM's report (its networks)
	"attachInterface": true, "detachInterface": true,
	// the report carries the host's templates: a build or a save makes one,
	// a delete removes one
	"createTemplate": true, "deleteTemplate": true,
	// a clone into a thin pool builds the image's template first when the
	// pool has none
	"cloneVolume": true,
}

// startInventory starts the reporter of a hypervisor daemon, or does not: with
// no usable store_url and store_token_file it logs one line naming why (never
// the file's content) and returns nil, and the daemon serves as usual. The
// first send happens in the background. opts configure the store client
// (tests inject their CA). The returned channel closes when the reporter has
// stopped, after ctx ends.
func startInventory(ctx context.Context, cfg *config.Config, r *hosts.Resolver, log *slog.Logger, opts ...storeclient.Option) (*app.InventoryReporter, <-chan struct{}) {
	if cfg == nil || cfg.Role != config.RoleHypervisor {
		return nil, nil
	}
	tok, err := cfg.StoreHostToken()
	if err != nil {
		log.Info("inventory reporting is off: " + err.Error())
		return nil, nil
	}
	client, err := storeclient.New(cfg.StoreURL, tok, opts...)
	if err != nil {
		log.Info("inventory reporting is off: store_url is not usable")
		return nil, nil
	}
	rep := app.NewInventoryReporter(app.InventoryReporterConfig{
		Host: r.Local(), Version: buildinfo.Version(), Store: client, Source: r.InventorySource(), Log: log,
		IPWait: cfg.IPWait(),
	})
	return rep, rep.Start(ctx)
}
