package cli

import (
	"fmt"
	"os"

	"github.com/resurgentech/vmtool/internal/app"
	"github.com/resurgentech/vmtool/pkg/vmtool"
	"github.com/spf13/cobra"
)

func screenshotCmd(e *env) *cobra.Command {
	var screen uint
	cmd := &cobra.Command{
		Use:   "screenshot <host/name> [file]",
		Short: "Save a VM's display to a file",
		Long: `Save one display of a running VM: the same bytes libvirt's screenshot
returns, the QXL framebuffer. QEMU sends a PPM (image/x-portable-pixmap).
The file is written on this machine and an existing file is overwritten.
With no file, the name is the VM's name plus an extension from the image
type (.ppm, .png, or .img), in the working directory.

A shut-off VM is refused. A guest with no graphical display can come back
blank or as the firmware splash. This is the display, not the login shell
(that is vmtool ssh and vmtool i).

The result is the file, so this command takes no --json.`,
		Example: `  vmtool screenshot hv1/web
  vmtool screenshot hv1/web web.ppm
  vmtool screenshot hv1/web --screen 0`,
		Annotations: map[string]string{annotationInteractive: "true"},
		Args:        cobra.RangeArgs(1, 2),
		RunE: withVM(e, func(m app.Manager, ref app.VMRef, cmd *cobra.Command, args []string) error {
			shot, err := e.service("").Screenshot(cmd.Context(), m, ref.Name, screen)
			if err != nil {
				return err
			}
			path := ref.Name + vmtool.ScreenshotExt(shot.MIME)
			if len(args) == 2 {
				path = args[1]
			}
			if err := os.WriteFile(path, shot.Data, 0o644); err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "%s\n%s\n", path, shot.MIME)
			return nil
		}),
	}
	cmd.Flags().UintVar(&screen, "screen", 0, "display head, 0-based (0 to 31; a vmtool domain has one)")
	return cmd
}
