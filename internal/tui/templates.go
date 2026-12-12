package tui

import (
	"context"
	"fmt"
	"strings"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/resurgentech/vmtool/internal/app"
	"github.com/resurgentech/vmtool/pkg/vmtool"
)

// The templates view (T from the VM list): every host's thin-pool templates,
// one row each, with the stale mark; D removes the selected one after the same
// confirm the VM delete uses. A template's clones are independent snapshots,
// so a removal never touches a VM.

// tplRow is one template row: the template and the host it is on. A host
// that did not answer is a row with Err set and no template.
type tplRow struct {
	app.TemplateInfo
	Host string
	Err  error
}

type templatesMsg struct{ rows []tplRow }

type templatesDoneMsg struct {
	logIdx int
	title  string
	status logStatus
	rows   []tplRow
}

// fetchTemplates lists every host's templates: through listTemplates when
// set, else app.ListAllTemplates over the resolver. It never returns nil.
func (m model) fetchTemplates() []tplRow {
	var hr []app.HostTemplates
	switch {
	case m.listTemplates != nil:
		hr = m.listTemplates(context.Background())
	case m.resolve != nil:
		hr = m.svc().ListAllTemplates(context.Background(), m.hostNames, m.resolve, app.ListTimeout)
	default:
		hr = []app.HostTemplates{{Host: m.host, Err: fmt.Errorf("host %q: no host resolver", m.host)}}
	}
	rows := []tplRow{}
	for _, h := range hr {
		if h.Err != nil {
			rows = append(rows, tplRow{Host: h.Host, Err: h.Err})
			continue
		}
		for _, t := range h.Templates {
			rows = append(rows, tplRow{TemplateInfo: t, Host: h.Host})
		}
	}
	return rows
}

func (m model) templatesCmd() tea.Cmd {
	return func() tea.Msg { return templatesMsg{rows: m.fetchTemplates()} }
}

func (m model) enterTemplatesMode() (tea.Model, tea.Cmd) {
	m.mode = modeTemplates
	m.tplCursor = 0
	return m, m.templatesCmd()
}

func (m *model) clampTemplateCursor() {
	if m.tplCursor >= len(m.tplRows) {
		m.tplCursor = len(m.tplRows) - 1
	}
	if m.tplCursor < 0 {
		m.tplCursor = 0
	}
}

func (m model) updateTemplates(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "esc", "q":
		m.mode = modeList
	case "ctrl+c":
		return m, tea.Quit
	case "up", "k":
		if m.tplCursor > 0 {
			m.tplCursor--
		}
	case "down", "j":
		if m.tplCursor < len(m.tplRows)-1 {
			m.tplCursor++
		}
	case "r":
		return m, m.templatesCmd()
	case "D":
		if m.tplCursor >= len(m.tplRows) || m.tplRows[m.tplCursor].Err != nil {
			return m, nil
		}
		row := m.tplRows[m.tplCursor]
		name := row.Host + "/" + row.Name
		warn := ""
		if row.Stale {
			warn = " (stale)"
		}
		m.confirmMsg = fmt.Sprintf("Delete template %q%s, %s in pool %s? Its %d clones keep working.", name, warn, row.LV, row.Pool, row.Clones)
		m.confirmBack = modeTemplates
		m.confirmAction = func() (tea.Model, tea.Cmd) {
			m.mode, m.confirmBack = modeTemplates, modeList
			return m.deleteTemplate(row)
		}
		m.mode = modeConfirm
	}
	return m, nil
}

// deleteTemplate removes row's template on its host, by LV name and pool (a
// name can match a current and a stale template at once), then lists again.
func (m model) deleteTemplate(row tplRow) (tea.Model, tea.Cmd) {
	name := row.Host + "/" + row.Name
	idx := m.addLog(fmt.Sprintf("delete template %s...", name))
	svc := m.svc()
	return m, func() tea.Msg {
		err := m.onHost(row.Host, func(mgr app.Manager) error {
			_, err := svc.DeleteTemplate(context.Background(), mgr, row.LV, row.Pool)
			return err
		})
		title, status := fmt.Sprintf("delete template %s (%s)", name, row.LV), logStatusDone
		if err != nil {
			title, status = fmt.Sprintf("delete template %s: error: %v", name, err), logStatusError
		}
		return templatesDoneMsg{logIdx: idx, title: title, status: status, rows: m.fetchTemplates()}
	}
}

// humanBytes is a compact binary size: 512B, 1K, 1.5M, 60G.
func humanBytes(n int64) string {
	if n <= 0 {
		return "0"
	}
	if n < 1<<10 {
		return fmt.Sprintf("%dB", n)
	}
	v, unit := float64(n), ""
	for _, u := range []string{"K", "M", "G", "T"} {
		v /= 1024
		unit = u
		if v < 1024 {
			break
		}
	}
	return strings.TrimSuffix(fmt.Sprintf("%.1f", v), ".0") + unit
}

func (m model) viewTemplates() string {
	var b strings.Builder
	b.WriteString(promptStyle.Render("Templates"))
	b.WriteString("\n\n")
	if len(m.tplRows) == 0 {
		b.WriteString("  No templates found.\n")
	} else {
		b.WriteString(statusStyle.Render(fmt.Sprintf("  %-28s %-6s %-14s %-12s %-8s %-8s %-6s %-6s %s", "NAME", "ORIGIN", "SHA256", "POOL", "SIZE", "USED", "CLONES", "STALE", "EXPORT")))
		b.WriteString("\n")
		for i, r := range m.tplRows {
			var line string
			switch {
			case r.Err != nil:
				line = fmt.Sprintf("  %-28s ERROR: %s", r.Host, strings.Join(strings.Fields(r.Err.Error()), " "))
			default:
				sha, stale := "-", "-"
				if r.SHA256 != "" {
					sha = r.SHA256[:min(12, len(r.SHA256))]
				}
				if r.Stale {
					stale = "stale"
				}
				line = fmt.Sprintf("  %-28s %-6s %-14s %-12s %-8s %-8s %-6d %-6s %s", r.Host+"/"+r.Name, r.Origin, sha, r.Pool,
					humanBytes(r.SizeBytes), humanBytes(r.UsedBytes), r.Clones, stale, tuiExportCell(r.TemplateInfo))
			}
			if i == m.tplCursor {
				b.WriteString(selectedStyle.Render("> " + line[2:]))
			} else {
				b.WriteString(line)
			}
			b.WriteString("\n")
		}
	}
	b.WriteString("\n")
	b.WriteString(helpStyle.Render("D=delete  r=refresh  esc=back"))
	b.WriteString("\n")
	return b.String()
}

// Save a VM as a project template (W on a shut-off VM in the VM list): a name
// prompt, then app.SaveTemplate on the VM's host. The host refuses a disk that
// is not on a thin pool, and the log shows why. tab toggles replace.
// When the VM's credential folder is absent, the form asks for a user and a
// password, each confirmed once, and records that login. It does not ask for
// a key. A mismatch refuses once and does not ask the host.

const (
	saveStepName = iota
	saveStepUser
	saveStepUser2
	saveStepPass
	saveStepPass2
)

// enterSaveTemplateMode asks for the template's name, or logs why the VM
// cannot be saved when it is not shut off.
func (m model) enterSaveTemplateMode(vm vmRow) (tea.Model, tea.Cmd) {
	ref := m.vmRef(vm)
	if vm.State != vmtool.StateShutoff {
		idx := m.addLog(fmt.Sprintf("save template %s: %s is %s: shut it down first: `vmtool stop %s`", ref, ref, vm.State, ref))
		m.log[idx].status = logStatusError
		return m, nil
	}
	m.saveRef, m.saveName, m.saveReplace = ref, "", false
	m.saveStep = saveStepName
	m.saveUser, m.saveUser2, m.savePass, m.savePass2 = "", "", "", ""
	m.mode = modeSaveTemplate
	return m, nil
}

func (m *model) saveBuf() *string {
	switch m.saveStep {
	case saveStepUser:
		return &m.saveUser
	case saveStepUser2:
		return &m.saveUser2
	case saveStepPass:
		return &m.savePass
	case saveStepPass2:
		return &m.savePass2
	default:
		return &m.saveName
	}
}

func (m model) updateSaveTemplate(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch k := msg.String(); k {
	case "ctrl+c":
		return m, tea.Quit
	case "esc":
		m.mode = modeList
	case "tab":
		m.saveReplace = !m.saveReplace
	case "backspace":
		p := m.saveBuf()
		if n := len(*p); n > 0 {
			*p = (*p)[:n-1]
		}
	case "enter":
		return m.submitSaveStep()
	default:
		if len(k) == 1 {
			*m.saveBuf() += k
		}
	}
	return m, nil
}

// submitSaveStep advances the save form. An empty field stays. A bad name is
// the app's refusal, with no password prompt. A confirm that differs refuses
// once: no retry, no host call, no .images write.
func (m model) submitSaveStep() (tea.Model, tea.Cmd) {
	if *m.saveBuf() == "" {
		return m, nil
	}
	switch m.saveStep {
	case saveStepName:
		if !vmtool.ValidImageName(m.saveName) {
			m.mode = modeList
			return m.saveTemplate(m.saveRef, m.saveName, m.saveReplace, app.ImageCredInput{})
		}
		if vmtool.HasVMCreds(m.saveRef.Host, m.saveRef.Name) {
			m.mode = modeList
			return m.saveTemplate(m.saveRef, m.saveName, m.saveReplace, app.ImageCredInput{})
		}
		m.saveStep = saveStepUser
		return m, nil
	case saveStepUser:
		m.saveStep = saveStepUser2
		return m, nil
	case saveStepUser2:
		if m.saveUser2 != m.saveUser {
			return m.refuseSave("username does not match")
		}
		m.saveStep = saveStepPass
		return m, nil
	case saveStepPass:
		m.saveStep = saveStepPass2
		return m, nil
	default:
		if m.savePass2 != m.savePass {
			return m.refuseSave("password does not match")
		}
		m.mode = modeList
		return m.saveTemplate(m.saveRef, m.saveName, m.saveReplace, app.ImageCredInput{
			User: m.saveUser, UserSet: true, Pass: m.savePass, PassSet: true,
		})
	}
}

func (m model) refuseSave(why string) (tea.Model, tea.Cmd) {
	idx := m.addLog(fmt.Sprintf("save template %s as %s: %s", m.saveRef, m.saveName, why))
	m.log[idx].status = logStatusError
	m.mode = modeList
	return m, nil
}

// saveTemplate saves ref as the template name on ref's host, then refreshes
// the VM rows. The log line names the extra disks left out. Preface records
// the login before the host is asked.
func (m model) saveTemplate(ref app.VMRef, name string, replace bool, cred app.ImageCredInput) (tea.Model, tea.Cmd) {
	idx := m.addLog(fmt.Sprintf("save template %s as %s...", ref, name))
	svc := m.svc()
	return m, func() tea.Msg {
		var saved app.SavedTemplate
		err := m.onHost(ref.Host, func(mgr app.Manager) error {
			var err error
			saved, err = svc.SaveTemplate(context.Background(), mgr, app.SaveTemplateInput{
				Host: ref.Host, VM: ref.Name, Name: name, Replace: replace, Preface: true, Cred: cred,
			})
			return err
		})
		title, status := fmt.Sprintf("save template %s as %s/%s (%s)", ref, ref.Host, name, saved.LV), logStatusDone
		if len(saved.ExtraDisks) > 0 {
			title += fmt.Sprintf("; extra disks (%s) are not part of the template", strings.Join(saved.ExtraDisks, ", "))
		}
		if err != nil {
			title, status = fmt.Sprintf("save template %s as %s: error: %v", ref, name, err), logStatusError
		}
		return cmdDoneMsg{logIdx: idx, title: title, status: status, vms: m.fetchRows()}
	}
}

func (m model) viewSaveTemplate() string {
	var b strings.Builder
	b.WriteString(promptStyle.Render("Save as template"))
	b.WriteString("\n\n")
	fmt.Fprintf(&b, "  VM:     %s (shut off; its boot disk is snapshotted, nothing else is touched)\n", m.saveRef)
	fmt.Fprintf(&b, "  Name:   %s%s\n", m.saveName, saveCursor(m.saveStep == saveStepName))
	if m.saveStep >= saveStepUser {
		fmt.Fprintf(&b, "  User:   %s%s\n", m.saveUser, saveCursor(m.saveStep == saveStepUser))
	}
	if m.saveStep >= saveStepUser2 {
		fmt.Fprintf(&b, "  User again: %s%s\n", m.saveUser2, saveCursor(m.saveStep == saveStepUser2))
	}
	if m.saveStep >= saveStepPass {
		fmt.Fprintf(&b, "  Password: %s%s\n", strings.Repeat("•", len(m.savePass)), saveCursor(m.saveStep == saveStepPass))
	}
	if m.saveStep >= saveStepPass2 {
		fmt.Fprintf(&b, "  Password again: %s%s\n", strings.Repeat("•", len(m.savePass2)), saveCursor(m.saveStep == saveStepPass2))
	}
	mark := " "
	if m.saveReplace {
		mark = "x"
	}
	fmt.Fprintf(&b, "  [%s] replace the saved template of that name (tab)\n\n", mark)
	help := "enter=save  tab=toggle replace  esc=cancel"
	if m.saveStep != saveStepName && m.saveStep != saveStepPass2 {
		help = "enter=next  tab=toggle replace  esc=cancel"
	}
	b.WriteString(helpStyle.Render(help))
	b.WriteString("\n")
	return b.String()
}

func saveCursor(on bool) string {
	if on {
		return "_"
	}
	return ""
}

// tuiExportCell is the EXPORT column: "-" with no export volume, else its
// size, "sha" when the digest is known, and when the daemon removes it.
func tuiExportCell(t app.TemplateInfo) string {
	x := t.Export
	if x == nil {
		return "-"
	}
	sum := "no sha"
	if x.SHA256 != "" {
		sum = "sha"
	}
	exp := ""
	if e := x.Expires(); !e.IsZero() {
		exp = ", expires " + e.UTC().Format("01-02 15:04")
	}
	return fmt.Sprintf("%s, %s%s", humanBytes(x.Bytes), sum, exp)
}
