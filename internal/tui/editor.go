package tui

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/Nick-800/burrow/internal/inspect"
)

// editState is an in-progress edit & resend. path survives a parse error so
// pressing e again reopens the same file.
type editState struct {
	path string
	of   int
}

type editorDoneMsg struct{ err error }

// pickEditor returns the editor command: $VISUAL, then $EDITOR (both may
// carry arguments), then nano, then vi from PATH.
func pickEditor(getenv func(string) string, lookPath func(string) (string, error)) ([]string, error) {
	for _, k := range []string{"VISUAL", "EDITOR"} {
		if f := strings.Fields(getenv(k)); len(f) > 0 {
			return f, nil
		}
	}
	for _, name := range []string{"nano", "vi"} {
		if p, err := lookPath(name); err == nil {
			return []string{p}, nil
		}
	}
	return nil, errors.New("no editor found: set $EDITOR")
}

// startEdit writes exchange id to a temp file (or reuses a kept one) and
// opens the editor on it.
func (m Model) startEdit(id int) (tea.Model, tea.Cmd) {
	if m.actions.Resend == nil {
		return m, nil
	}
	if m.edit.path == "" {
		ex, ok := m.store.Get(id)
		if !ok {
			return m, nil
		}
		if ex.ReqTruncated {
			return m.setFlash(styleBad.Render("✕ " + inspect.ErrTruncatedBody.Error()))
		}
		f, err := os.CreateTemp("", "burrow-*.http")
		if err != nil {
			return m.setFlash(styleBad.Render("✕ " + err.Error()))
		}
		_, werr := f.Write(inspect.MarshalRaw(ex))
		if cerr := f.Close(); werr == nil {
			werr = cerr
		}
		if werr != nil {
			_ = os.Remove(f.Name())
			return m.setFlash(styleBad.Render("✕ " + werr.Error()))
		}
		m.edit = editState{path: f.Name(), of: id}
	}
	argv, err := pickEditor(os.Getenv, exec.LookPath)
	if err != nil {
		return m.setFlash(styleBad.Render("✕ " + err.Error()))
	}
	cmd := exec.Command(argv[0], append(argv[1:], m.edit.path)...)
	return m, tea.ExecProcess(cmd, func(err error) tea.Msg { return editorDoneMsg{err: err} })
}

// finishEdit reads the edited file and sends it.
func (m Model) finishEdit(msg editorDoneMsg) (tea.Model, tea.Cmd) {
	edit := m.edit
	if edit.path == "" {
		return m, nil
	}
	if msg.err != nil {
		return m.setFlash(styleBad.Render(fmt.Sprintf("✕ editor: %v (file kept at %s, press e to retry)", msg.err, edit.path)))
	}
	raw, err := os.ReadFile(edit.path)
	if err != nil {
		m.edit = editState{}
		return m.setFlash(styleBad.Render("✕ " + err.Error()))
	}
	send := m.actions.Resend
	return m, func() tea.Msg {
		newID, err := send(raw, edit.of)
		if err != nil {
			return editSentMsg{err: err, path: edit.path}
		}
		_ = os.Remove(edit.path)
		return editSentMsg{newID: newID}
	}
}

type editSentMsg struct {
	newID int
	err   error
	path  string
}

func (m Model) editSent(msg editSentMsg) (tea.Model, tea.Cmd) {
	var pe *inspect.ParseError
	switch {
	case msg.err == nil:
		m.edit = editState{}
		return m.setFlash(styleOnline.Render(fmt.Sprintf("✎ sent #%d", msg.newID)))
	case errors.As(msg.err, &pe):
		return m.setFlash(styleBad.Render(fmt.Sprintf("✕ %v (file kept at %s, press e to fix it)", msg.err, msg.path)))
	default:
		_ = os.Remove(msg.path)
		m.edit = editState{}
		return m.setFlash(styleBad.Render("✕ " + msg.err.Error()))
	}
}
