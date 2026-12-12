package cli

import (
	"fmt"
	"io"
	"os"
	"strings"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"github.com/resurgentech/vmtool/internal/api"
	"github.com/resurgentech/vmtool/internal/app"
	"github.com/resurgentech/vmtool/pkg/vmtool"
)

func templatesCmd(e *env) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "templates",
		Short: "Manage the thin-pool templates of a hypervisor",
		Long: `A thin pool holds one template per (image, SHA-256), built from the host's cached
image the first time a VM is created into the pool; a clone is a thin snapshot
of it. Templates are removed only here. A stale template is an image template
whose image is no longer the host's current copy under that name. A saved
template is a project template: a snapshot of a shut-off VM's boot disk (see
"save"). Removing a template never touches its clones.

A template is per host: it lives in one host's thin pool, and nothing copies it
to another host. To use one elsewhere, "export" writes it into its host's image
cache as a qcow2 image, "vmtool images pull <host>/<name>" brings that to this
machine's image_dir (or "export --push" sends it to the store), and a create on
any host then builds its own template from it, as from a base image.

A template is the disk as it was saved, and vmtool does not check that it is fit
to clone: the author makes it so. The requirements, and what a clone shows when
one is not met, are in the README, "What a template must be". The thick pools
and their VMs are not touched by any of these commands.

Typical flow:
  vmtool images creds img1 --ssh-user USER --ssh-pass PASS  # when the image has no recorded login
  vmtool create hv1/build1 img1 --pool nvme-thin --playbook setup_bot.yml  # bot's password and key
  ...install as bot, clean histories, tokens and git credentials, reset the guest (README)...
  vmtool stop hv1/build1
  vmtool templates save hv1/build1 t1-tpl                   # copies bot's login into .images/t1-tpl/
  vmtool create hv1/job1 t1-tpl --pool nvme-thin --playbook rotate_bot.yml  # its own bot login
  ssh job1.hv1.vmtool true

A password-only template (build VM made without setup_bot.yml) still works;
rotate_bot.yml at create makes bot on the clone from it.`,
	}
	cmd.AddCommand(templatesListCmd(e), templatesPrepareCmd(e), templatesDeleteCmd(e), templatesPruneCmd(e), templatesSaveCmd(e), templatesExportCmd(e))
	return cmd
}

func templatesListCmd(e *env) *cobra.Command {
	var host string
	var stale bool
	cmd := &cobra.Command{
		Use:     "list",
		Short:   "List templates on every host (or one), named host/name",
		Aliases: []string{"ls"},
		Long: `List the templates of this host and every configured host, each queried
concurrently with a 5 s timeout. An unreachable host is one row,
"<host>  ERROR: <why>". A network home (hosts: vms: false) is not asked: it is
one row, "<host>  network home: runs no VMs". With --host, only that host (a
network home too, which is then asked), and its failure is the command's
error. A host with no thin pools has no rows. --stale lists only
stale templates. SHA256 shows the first 12 hex digits, which are also the
suffix of the template's LV name (vmtpl-<12 hex>). The last column, EXPORT, is
"-" when the template has no export on the NVMe array, else the export's size,
whether its sha256 is known, and when it expires (an export is kept 24 hours).`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			r := e.resolver()
			names := r.AllNames()
			if host != "" {
				if err := r.Check(host); err != nil {
					return err
				}
				names = []string{host}
			}
			svc := e.service("")
			if host != "" {
				svc.NetworkHome = nil // a host named explicitly is asked, a home included
			}
			rows := svc.ListAllTemplates(cmd.Context(), names, r.Resolve, app.ListTimeout)
			if host != "" && rows[0].Err != nil {
				return rows[0].Err
			}
			rows = leaveOutOwnNameTemplates(cmd.ErrOrStderr(), e, rows)
			if jsonMode(cmd) {
				return emit(cmd, templatesListObject(rows, stale))
			}
			return writeTemplateTable(cmd.OutOrStdout(), rows, stale)
		},
	}
	cmd.Example = `  vmtool templates list
  vmtool templates list --host hv1 --stale
  vmtool templates list --json

  Tip: with --json stdout is {"templates", "errors", "network_homes"}: each
  template is the API's TemplateInfo with its host; a host that did not answer
  is a {host, error} row under errors, and the exit status stays 0.`
	cmd.Flags().StringVar(&host, "host", "", "list only this host's templates")
	cmd.Flags().BoolVar(&stale, "stale", false, "list only stale templates")
	return cmd
}

// leaveOutOwnNameTemplates is leaveOutOwnName for template rows.
func leaveOutOwnNameTemplates(stderr io.Writer, e *env, rows []app.HostTemplates) []app.HostTemplates {
	r := e.resolver()
	out := rows[:0:0]
	for _, h := range rows {
		if h.Host == r.Local() && !r.OwnListed() && h.Err != nil && strings.HasPrefix(h.Err.Error(), noLocalBackend) {
			fmt.Fprintf(stderr, "note: %s; %s left out of this listing\n", oneLine(h.Err.Error()), h.Host)
			continue
		}
		out = append(out, h)
	}
	return out
}

// apiTemplate is a template as the REST API's TemplateInfo (the server builds
// the same from the same fields; server.toAPITemplate is unexported there).
func apiTemplate(t app.TemplateInfo) api.TemplateInfo {
	nonEmpty := func(s string) *string {
		if s == "" {
			return nil
		}
		return &s
	}
	out := api.TemplateInfo{
		Name: t.Name, Origin: api.TemplateInfoOrigin(t.Origin), Pool: t.Pool, Lv: t.LV,
		SizeBytes: t.SizeBytes, UsedBytes: t.UsedBytes, Clones: t.Clones, Stale: t.Stale,
		Image: nonEmpty(t.Image), Sha256: nonEmpty(t.SHA256),
	}
	if !t.Created.IsZero() {
		c := t.Created
		out.Created = &c
	}
	if x := t.Export; x != nil {
		e := &api.TemplateExport{Bytes: x.Bytes, Sha256: nonEmpty(x.SHA256)}
		if exp := x.Expires(); !exp.IsZero() {
			e.Expires = &exp
		}
		out.Export = e
	}
	return out
}

// templatesJSON is `templates list --json`: the templates of every host that
// answered (the API's TemplateInfo and the host), the hosts that did not as
// {host, error} rows, and the network homes (hosts that run no VMs).
type templatesJSON struct {
	Templates    []templateRowJSON `json:"templates"`
	Errors       []hostErrJSON     `json:"errors"`
	NetworkHomes []string          `json:"network_homes"`
}

type templateRowJSON struct {
	Host string `json:"host"`
	api.TemplateInfo
}

func templatesListObject(rows []app.HostTemplates, stale bool) templatesJSON {
	out := templatesJSON{Templates: []templateRowJSON{}, Errors: []hostErrJSON{}, NetworkHomes: []string{}}
	for _, h := range rows {
		switch {
		case h.Err != nil:
			out.Errors = append(out.Errors, hostErrJSON{Host: h.Host, Error: oneLine(h.Err.Error())})
		case h.NetworkHome:
			out.NetworkHomes = append(out.NetworkHomes, h.Host)
		default:
			for _, t := range h.Templates {
				if stale && !t.Stale {
					continue
				}
				out.Templates = append(out.Templates, templateRowJSON{Host: h.Host, TemplateInfo: apiTemplate(t)})
			}
		}
	}
	return out
}

// writeTemplateTable prints the combined listing: one row per template, one
// ERROR row per host that did not answer. Only stale rows with stale set.
func writeTemplateTable(out io.Writer, rows []app.HostTemplates, stale bool) error {
	w := tabwriter.NewWriter(out, 0, 4, 2, ' ', 0)
	fmt.Fprintln(w, "NAME\tORIGIN\tIMAGE\tSHA256\tPOOL\tSIZE\tUSED\tCLONES\tSTALE\tCREATED\tEXPORT")
	for _, h := range rows {
		if h.Err != nil {
			fmt.Fprintf(w, "%s\tERROR: %s\n", h.Host, oneLine(h.Err.Error()))
			continue
		}
		if h.NetworkHome {
			fmt.Fprintf(w, "%s\tnetwork home: runs no VMs\n", h.Host)
			continue
		}
		for _, t := range h.Templates {
			if stale && !t.Stale {
				continue
			}
			image, sha := dash(t.Image), dash(shortSHA(t.SHA256))
			isStale := "no"
			if t.Stale {
				isStale = "yes"
			}
			created := "-"
			if !t.Created.IsZero() {
				created = t.Created.UTC().Format("2006-01-02 15:04")
			}
			fmt.Fprintf(w, "%s/%s\t%s\t%s\t%s\t%s\t%s\t%s\t%d\t%s\t%s\t%s\n", h.Host, t.Name, t.Origin, image, sha, t.Pool,
				formatPoolBytes(t.SizeBytes), formatPoolBytes(t.UsedBytes), t.Clones, isStale, created, exportCell(t))
		}
	}
	return w.Flush()
}

func dash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

func shortSHA(s string) string {
	if len(s) > 12 {
		return s[:12]
	}
	return s
}

func templatesPrepareCmd(e *env) *cobra.Command {
	var pool string
	cmd := &cobra.Command{
		Use:   "prepare <host> <image>",
		Short: "Build an image template on a host ahead of the first create",
		Long: `Build the template of <image> in a thin pool of <host> now, so the first create
into the pool does not pay for it. The image is first put on the host exactly as
create does (the store's copy, a relay, or an upload from this machine); then
the host builds the template from its cached copy. The image's recorded login
is required; prepare does not ask for another. A template that already
exists is left as it is. Without --pool the host's default pool is used.`,
		Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			host, image := args[0], args[1]
			r := e.resolver()
			m, release, err := r.Resolve(host)
			if err != nil {
				return err
			}
			defer release()
			errw := cmd.ErrOrStderr()
			t, err := e.service("").PrepareTemplate(cmd.Context(), m, app.PrepareTemplateInput{
				Host: host, Image: image, Pool: pool, Preface: true,
				OnProgress: func(ev app.ProgressEvent) {
					if imageTransferProgress(errw, ev) {
						return
					}
					if ev.Status == "done" && ev.Detail != "" {
						fmt.Fprintln(errw, ev.Detail)
					}
				},
			})
			if err != nil {
				return printAppErrFor(cmd, err)
			}
			fmt.Fprintf(humanOut(cmd), "Template %s/%s is ready in pool %s (%s, %s, %d clones)\n",
				host, t.Name, t.Pool, t.LV, formatPoolBytes(t.SizeBytes), t.Clones)
			if jsonMode(cmd) {
				return emit(cmd, apiTemplate(t))
			}
			return nil
		},
	}
	cmd.Example = `  vmtool templates prepare hv1 ubuntu-24.04.qcow2
  vmtool templates prepare --json hv1 ubuntu-24.04.qcow2 --pool nvme-thin

  Tip: prepare blocks until the host has built the template (the image is put
  on the host first if it is not there). With --json the template is the API's
  TemplateInfo on stdout, and progress goes to stderr.`
	cmd.Flags().StringVar(&pool, "pool", "", "thin pool (default: the host's default pool)")
	return cmd
}

// parseTemplateRef splits host/<name>. Both parts must be plain names; the
// host is checked against the hosts this vmtool serves by Resolve.
func parseTemplateRef(s string) (host, name string, err error) {
	host, name, ok := strings.Cut(s, "/")
	if !ok || !vmtool.ValidMachineName(host) || !vmtool.ValidImageName(name) {
		return "", "", fmt.Errorf("%q: want host/<template name> (or host/<LV name>, vmtpl-<12 hex>), each letters, digits, '.', '_', '-'", s)
	}
	return host, name, nil
}

func templatesDeleteCmd(e *env) *cobra.Command {
	var pool string
	cmd := &cobra.Command{
		Use:     "delete <host>/<name>",
		Short:   "Remove one template; the VMs cloned from it keep working",
		Aliases: []string{"rm"},
		Long: `Remove the template <name> (its name, or its LV name vmtpl-<12 hex> as the list
shows in SHA256) from <host>. Its clones are independent snapshots and are not
touched. When <name> matches more than one template (a current and a stale one
of the same image, or the same name in two pools) nothing is removed and the
candidates are listed: repeat with the LV name, and --pool if it is in two.
A name that is not a template is not found; a VM's volume is never removed.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			host, name, err := parseTemplateRef(args[0])
			if err != nil {
				return err
			}
			m, release, err := e.resolver().Resolve(host)
			if err != nil {
				return err
			}
			defer release()
			t, err := e.service("").DeleteTemplate(cmd.Context(), m, name, pool)
			if err != nil {
				return printAppErrFor(cmd, err)
			}
			fmt.Fprintf(humanOut(cmd), "Template %s/%s (%s in pool %s) removed; its %d clones are unaffected\n", host, t.Name, t.LV, t.Pool, t.Clones)
			if jsonMode(cmd) {
				return emit(cmd, apiTemplate(t))
			}
			return nil
		},
	}
	cmd.Example = `  vmtool templates delete hv1/ubuntu-24.04.qcow2
  vmtool templates delete --json hv1/vmtpl-abababababab --pool nvme-thin

  Tip: with --json the removed template is the API's TemplateInfo on stdout.`
	cmd.Flags().StringVar(&pool, "pool", "", "only the template in this thin pool")
	return cmd
}

// prunedJSON is `templates prune --json`: the host and the templates removed
// (each the API's TemplateInfo), an empty list when none was stale.
type prunedJSON struct {
	Host    string             `json:"host"`
	Removed []api.TemplateInfo `json:"removed"`
}

func templatesPruneCmd(e *env) *cobra.Command {
	return &cobra.Command{
		Example: `  vmtool templates prune hv1
  vmtool templates prune --json hv1

  Tip: with --json stdout is {"host", "removed"}, removed being the templates
  taken away (the API's TemplateInfo); none stale is an empty list. A failure
  part way is the error object on stderr, the removed ones' lines before it.`,
		Use:   "prune <host>",
		Short: "Remove every stale template on a host",
		Long: `Remove the stale image templates of <host>: those whose image is no longer the
host's current copy under that name. Current templates and saved templates are
never removed, and neither are any clones. A removed template's export (the
thick vmexp-<12 hex> volume "templates export" makes on the NVMe array) goes
with it; other exports are removed by the daemon 24 hours after they were made.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			host := args[0]
			m, release, err := e.resolver().Resolve(host)
			if err != nil {
				return err
			}
			defer release()
			removed, err := e.service("").PruneTemplates(cmd.Context(), m)
			out := humanOut(cmd)
			for _, t := range removed {
				fmt.Fprintf(out, "removed %s/%s (%s in pool %s)\n", host, t.Name, t.LV, t.Pool)
			}
			if err != nil {
				return printAppErrFor(cmd, err)
			}
			if jsonMode(cmd) {
				obj := prunedJSON{Host: host, Removed: make([]api.TemplateInfo, len(removed))}
				for i, t := range removed {
					obj.Removed[i] = apiTemplate(t)
				}
				return emit(cmd, obj)
			}
			if len(removed) == 0 {
				fmt.Fprintf(out, "No stale templates on %s\n", host)
				return nil
			}
			fmt.Fprintf(out, "Removed %d stale templates from %s\n", len(removed), host)
			return nil
		},
	}
}

// requirementsPointer ends the output of a save: where the author reads what a
// template must be before cloning it.
const requirementsPointer = `Before cloning, check the template requirements: README.md, "What a template must be".`

func templatesSaveCmd(e *env) *cobra.Command {
	var replace bool
	var creds imageCredFlags
	cmd := &cobra.Command{
		Use:   "save <host>/<vm> <name>",
		Short: "Save a shut-off VM on a thin pool as a project template",
		Long: `Save the boot disk of the shut-off VM <host>/<vm> as the template <name> on the
same host: a thin snapshot in the VM's own pool, made by the host in one step.
vmtool does not boot, mount, inspect or change the disk, and the VM and its
disk are untouched, so it still starts. Clone the template into new VMs with
create, giving <name> as the image. The template belongs to <host> only.

The VM must be shut off (vmtool stop <host>/<vm>; stop asks the guest to shut
down, so wait until it is off, and poweroff is a forced stop that leaves a
dirty filesystem) and its boot disk must be a thin volume vmtool made, so the
VM must be on a thin pool. Extra disks are not part of the template. <name>
must not be the name of a template or a cached image on the host; --replace
replaces a saved template of that name (after the new one exists), never an
image template or a cached image.

That is all vmtool checks. It does not check that the disk is fit to clone:
that the guest was shut down cleanly and not booted since its reset, that it has
no machine-id, keys, tokens or logins that every clone must not share, that
create can still log in and grow it. The author does that: see the README,
"What a template must be".

The login is copied from .machines/<vm>.<host>.vmtool/ into .images/<name>/.
When that folder is absent, pass --creds, or --ssh-user and --ssh-pass
(optional --ssh-keydir), or set VMTOOL_SSH_USER and VMTOOL_SSH_PASSWORD.
--creds cannot be combined with --ssh-user, --ssh-pass, or --ssh-keydir, and
none of those flags may be added when the VM folder is already the login.
The password is not written into the volume.`,
		Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			in, err := creds.input(cmd)
			if err != nil {
				return err
			}
			ref, err := app.ParseVMRef(args[0], e.resolver().Local())
			if err != nil {
				return printAppErr(err)
			}
			if in.NeedsPrompt() {
				st, statErr := os.Lstat(vmtool.CredsDir(ref.Host, ref.Name))
				if statErr != nil || !st.IsDir() {
					in, err = promptIfTTY(cmd, in)
					if err != nil {
						return err
					}
				}
			}
			m, release, err := e.resolver().Resolve(ref.Host)
			if err != nil {
				return err
			}
			defer release()
			t, err := e.service("").SaveTemplate(cmd.Context(), m, app.SaveTemplateInput{
				Host: ref.Host, VM: ref.Name, Name: args[1], Replace: replace, Preface: true, Cred: in})
			if err != nil {
				return printAppErrFor(cmd, err)
			}
			out := humanOut(cmd)
			fmt.Fprintf(out, "Template %s/%s saved from %s (%s in pool %s, %s)\n", ref.Host, t.Name, ref, t.LV, t.Pool, formatPoolBytes(t.SizeBytes))
			if len(t.ExtraDisks) > 0 {
				fmt.Fprintf(out, "warning: extra disks (%s) are not part of the template\n", strings.Join(t.ExtraDisks, ", "))
			}
			fmt.Fprintln(out, requirementsPointer)
			if jsonMode(cmd) {
				obj := apiTemplate(t.TemplateInfo)
				if len(t.ExtraDisks) > 0 {
					obj.ExtraDisks = &t.ExtraDisks
				}
				return emit(cmd, obj)
			}
			return nil
		},
	}
	cmd.Example = `  vmtool templates save hv1/build1 t1-tpl
  vmtool templates save hv1/build1 t1-tpl --ssh-user USER --ssh-pass PASS
  vmtool templates save --json hv1/build1 t1-tpl --replace

  Tip: the VM must be shut off first (vmtool stop, then wait). With --json the
  template is the API's TemplateInfo on stdout (extra_disks lists the VM's
  other disks, which are not part of it); the notes go to stderr.
  --creds cannot be combined with --ssh-user, --ssh-pass, or --ssh-keydir.`
	cmd.Flags().BoolVar(&replace, "replace", false, "replace the saved template of that name (never an image template or a cached image)")
	creds.add(cmd)
	return cmd
}

// exportJSON is `templates export --json`: the exported image, and with
// --push the image the store now holds.
type exportJSON struct {
	Host   string          `json:"host"`
	Name   string          `json:"name"`
	SHA256 string          `json:"sha256,omitempty"`
	Size   int64           `json:"size"`
	Path   string          `json:"path,omitempty"`
	Store  *storeImageJSON `json:"store,omitempty"`
}

func templatesExportCmd(e *env) *cobra.Command {
	var pool string
	var push bool
	cmd := &cobra.Command{
		Use:   "export <host>/<name>",
		Short: "Export a template onto the host's NVMe array as a qcow2 volume, kept 24 hours",
		Long: `Have <host>'s daemon convert the template <name> (its name, or its LV name
vmtpl-<12 hex>) into a qcow2 file on a temporary volume on the
host's NVMe array (its volume group). It is not in the image cache and not on
the boot drive: "images list <host>" does not show it and "images delete" does
not apply. The volume is kept 24 hours, then removed by the daemon. "vmtool
templates list" shows each export in its EXPORT column and when it expires;
deleting the template (or "vmtool templates prune <host>" removing it) removes it sooner.
Take it to another machine in that time with "vmtool images pull <host>/<name>"
(the image is called by the template's name) and create from it there as from
any base image (the first create on a host builds that host's own template from
it). A template is per host, and this is how one leaves it.

The volume is a thick logical volume named vmexp-<12 hex> in the array's volume
group. "virsh vol-list nvme" shows it; it is vmtool's, leave it. Its size is
what a fully allocated qcow2 of the template needs. The export is refused,
before anything is written, when the space
free outside the thin pool, less that size, would fall below 10 % of the thin
pool's size (the room the pool keeps to grow); the message gives the sizes. There is no fallback to
the boot drive.

The export does not compute the SHA-256. The daemon computes it while it sends
the bytes to "images pull" (as a trailer after the last byte, checked there),
and with --push it reads the volume once first. A name already in the host's
image cache is refused unless it is this same template's own cached image; an
image template exports only as the cached image it came from. Only a saved
template makes a new export, and a replaced one ("templates save --replace")
gets a fresh export when exported again. Use --pool when the name is in more
than one thin pool.

With --push the image then goes straight from <host>'s daemon into the store,
as an image of the template's name, with no copy on this machine: the daemon
reads the export once for its digest first (the store wants it before the
bytes), and the digest and size go to the store, which verifies the stream
against them, as for "vmtool images push". Needs a store (server: in config.yml and
VMTOOL_SERVER_TOKEN, and the store must answer); without one --push is refused
before <host> is contacted: use "vmtool images pull <host>/<name>" and
"vmtool images push" instead. The store decides what happens when it already
has an image of that name. The login in .images/<name>/ is stored with it.

The export requires the login already recorded for that name (.images/<name>/,
from templates save or images creds). It does not ask for one. A missing
record is refused before the host writes the volume.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			host, name, err := parseTemplateRef(args[0])
			if err != nil {
				return err
			}
			m, release, err := e.resolver().Resolve(host)
			if err != nil {
				return err
			}
			defer release()
			errw := cmd.ErrOrStderr()
			hashing := false
			pushing := false
			tp := transferProgress(errw, "pushing")
			in := app.ExportTemplateInput{Host: host, Name: name, Pool: pool,
				OnProgress: func(ev app.ProgressEvent) {
					if ev.Stage == "push" {
						switch {
						case ev.Status == "start":
							pushing = true
							fmt.Fprintln(errw)
							fmt.Fprintln(errw, ev.Detail)
						case ev.Status == "progress":
							tp(ev.Sent, ev.Total)
						}
						return
					}
					if ev.Stage != "export" {
						return
					}
					switch {
					case ev.Status == "start":
						fmt.Fprintln(errw, ev.Detail)
					case ev.Status == "progress" && ev.Detail == "hash":
						if !hashing {
							hashing = true
							fmt.Fprintln(errw)
						}
						if ev.Total > 0 {
							fmt.Fprintf(errw, "\rhashing: %3d%%", ev.Sent*100/ev.Total)
						}
					case ev.Status == "progress":
						fmt.Fprintf(errw, "\rexporting: %d MiB written", ev.Sent>>20)
					}
				}}
			var img app.ExportedImage
			var res app.ExportedToStore
			if push {
				res, err = e.service("").ExportTemplateToStore(cmd.Context(), m, in)
				img = res.Image
			} else {
				img, err = e.service("").ExportTemplate(cmd.Context(), m, in)
			}
			// pushing: the export's line was ended when the push began, and the
			// push's own line ends itself when it completes.
			if (hashing || err == nil) && !pushing {
				fmt.Fprintln(errw)
			} else if err != nil && pushing {
				fmt.Fprintln(errw)
			}
			if err != nil {
				return printAppErr(err)
			}
			out := humanOut(cmd)
			if push {
				fmt.Fprintf(out, "Image %s is in the store (%d bytes, sha256 %s), exported from %s/%s\n", res.Store.Name, res.Store.Size, res.Store.SHA256, host, name)
			} else {
				fmt.Fprintln(out, app.ExportedLine(host, img))
				fmt.Fprintf(out, "Take it to another machine with: vmtool images pull %s/%s\n", host, img.Name)
			}
			if jsonMode(cmd) {
				obj := exportJSON{Host: host, Name: img.Name, SHA256: img.SHA256, Size: img.Size, Path: img.Path}
				if push {
					obj.Store = &storeImageJSON{Name: res.Store.Name, Size: res.Store.Size, SHA256: res.Store.SHA256}
				}
				return emit(cmd, obj)
			}
			return nil
		},
	}
	cmd.Example = `  vmtool templates export hv1/t1-tpl
  vmtool templates export --json hv1/t1-tpl --push

  Tip: export blocks until the volume is written (and, with --push, until the
  store has the image). With --json stdout is {"host", "name", "sha256",
  "size"} and, with --push, a "store" object; progress goes to stderr. The
  export is kept 24 hours.`
	cmd.Flags().StringVar(&pool, "pool", "", "only the template in this thin pool")
	cmd.Flags().BoolVar(&push, "push", false, "then push the image straight from the host into the store (needs a store)")
	return cmd
}

// exportCell is the EXPORT column: "-" for a template with no export volume,
// else its size, whether its SHA-256 is known, and when the daemon removes it.
func exportCell(t app.TemplateInfo) string {
	x := t.Export
	if x == nil {
		return "-"
	}
	sum := "sha256 not yet known"
	if x.SHA256 != "" {
		sum = "sha256 known"
	}
	exp := "expiry unknown"
	if e := x.Expires(); !e.IsZero() {
		exp = "expires " + e.UTC().Format("2006-01-02 15:04")
	}
	return fmt.Sprintf("%s, %s, %s", formatPoolBytes(x.Bytes), sum, exp)
}
