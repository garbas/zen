package board

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/mgreau/zen/internal/config"
	"github.com/mgreau/zen/internal/review"
)

func pickerConfig(t *testing.T) *config.Config {
	t.Helper()
	cfg, err := config.Parse([]byte(`
review_command: launch {full_name} {number} {kind} {level}
review_choices:
  kind:  { values: [code, spec, security], default: code }
  level: { values: [quick, standard, deep], default: standard }
repos:
  zen: { full_name: o/zen, base_path: /tmp }
`))
	if err != nil {
		t.Fatal(err)
	}
	return cfg
}

func key(s string) tea.KeyMsg {
	switch s {
	case "enter":
		return tea.KeyMsg{Type: tea.KeyEnter}
	case "esc":
		return tea.KeyMsg{Type: tea.KeyEsc}
	case "right":
		return tea.KeyMsg{Type: tea.KeyRight}
	case "left":
		return tea.KeyMsg{Type: tea.KeyLeft}
	case "tab":
		return tea.KeyMsg{Type: tea.KeyTab}
	}
	return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(s)}
}

func TestReviewPicker_enterKeepsDefaults(t *testing.T) {
	cfg := pickerConfig(t)
	p := newReviewPicker("zen", 7, cfg.ReviewChoices, cfg.ReviewExclude)
	if got := p.update(key("enter")); got != pickerOpen {
		t.Fatalf("after first enter = %v, want still open", got)
	}
	if got := p.update(key("enter")); got != pickerDone {
		t.Fatalf("after second enter = %v, want done", got)
	}
	if want := map[string]string{"kind": "code", "level": "standard"}; !reflect.DeepEqual(p.picked, want) {
		t.Errorf("picked = %v, want %v", p.picked, want)
	}
}

func TestReviewPicker_moveAndWrap(t *testing.T) {
	cfg := pickerConfig(t)
	p := newReviewPicker("zen", 7, cfg.ReviewChoices, cfg.ReviewExclude)
	p.update(key("left")) // code -> wraps to security
	p.update(key("enter"))
	p.update(key("right")) // standard -> deep
	if got := p.update(key("enter")); got != pickerDone {
		t.Fatalf("picker not done: %v", got)
	}
	if want := map[string]string{"kind": "security", "level": "deep"}; !reflect.DeepEqual(p.picked, want) {
		t.Errorf("picked = %v, want %v", p.picked, want)
	}
}

func TestReviewPicker_escCancels(t *testing.T) {
	cfg := pickerConfig(t)
	p := newReviewPicker("zen", 7, cfg.ReviewChoices, cfg.ReviewExclude)
	p.update(key("enter"))
	if got := p.update(key("esc")); got != pickerCanceled {
		t.Errorf("esc = %v, want canceled", got)
	}
}

func boardWithReviewRow(cfg *config.Config) Model {
	m := NewModel(cfg)
	m.reviewRows = []ReviewRow{{Number: 7, Repo: "zen", Title: "t"}}
	m.toggleFocus()
	m.resize()
	return m
}

func TestBoard_shiftVOpensPickerAndEscClosesIt(t *testing.T) {
	m := boardWithReviewRow(pickerConfig(t))
	next, cmd := m.Update(key("V"))
	m = next.(Model)
	if m.picker == nil || cmd != nil {
		t.Fatalf("V did not open the picker without launching (picker=%v)", m.picker)
	}
	if !strings.Contains(m.View(), "kind") {
		t.Errorf("view does not show the kind step:\n%s", m.View())
	}
	next, cmd = m.Update(key("esc"))
	m = next.(Model)
	if m.picker != nil || cmd != nil || m.quitting {
		t.Errorf("esc: picker=%v cmd=%v quitting=%v, want closed, no launch, board still open", m.picker, cmd != nil, m.quitting)
	}
}

func TestBoard_pickerLaunchesAfterLastStep(t *testing.T) {
	m := boardWithReviewRow(pickerConfig(t))
	next, _ := m.Update(key("V"))
	next, _ = next.(Model).Update(key("enter"))
	next, cmd := next.(Model).Update(key("enter"))
	if next.(Model).picker != nil || cmd == nil {
		t.Fatal("the last enter did not close the picker and launch")
	}
}

func TestBoard_shiftVUnboundWithoutReviewCommand(t *testing.T) {
	cfg := &config.Config{Repos: map[string]config.RepoConfig{"zen": {FullName: "o/zen"}}}
	m := boardWithReviewRow(cfg)
	next, cmd := m.Update(key("V"))
	if next.(Model).picker != nil || cmd != nil {
		t.Error("V did something with review_command unset")
	}
	if len(m.reviewTable.Columns()) != 6 {
		t.Errorf("review table has %d columns, want 6 (no SESSION)", len(m.reviewTable.Columns()))
	}
}

func TestReviewArgs(t *testing.T) {
	cfg := pickerConfig(t)
	got := reviewArgs(cfg, "zen", 7, map[string]string{"level": "deep", "kind": "spec"})
	want := []string{"review", "7", "--repo", "zen", "--choice", "kind=spec", "--choice", "level=deep"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("reviewArgs = %q, want %q", got, want)
	}
	if got := reviewArgs(cfg, "zen", 7, nil); !reflect.DeepEqual(got, want[:4]) {
		t.Errorf("reviewArgs without choices = %q, want %q", got, want[:4])
	}
}

func TestAttachSessionStatus(t *testing.T) {
	cfg := pickerConfig(t)
	rows := []ReviewRow{{Repo: "zen", Number: 1}, {Repo: "zen", Number: 2}, {Repo: "zen", Number: 3}, {Repo: "zen", Number: 4}}
	load := func() (map[string]review.Session, error) {
		return map[string]review.Session{
			review.Key("o/zen", 1): {SessionID: "live"},
			review.Key("o/zen", 2): {SessionID: "old"},
			review.Key("o/zen", 3): {SessionID: "broken"},
		}, nil
	}
	status := func(id string) (string, bool, error) {
		switch id {
		case "live":
			return "running", true, nil
		case "old":
			return "", false, nil
		}
		return "", false, errors.New("agent-deck failed")
	}
	attachSessionStatus(context.Background(), cfg, rows, load, status)
	got := []string{rows[0].Session, rows[1].Session, rows[2].Session, rows[3].Session}
	if want := []string{"running", sessionGone, sessionUnknown, ""}; !reflect.DeepEqual(got, want) {
		t.Errorf("sessions = %q, want %q", got, want)
	}
}

func excludeConfig(t *testing.T) *config.Config {
	t.Helper()
	cfg, err := config.Parse([]byte(`
review_command: launch {full_name} {number} {level} {output}
review_choices:
  level:  { values: [quick, standard, deep], default: standard }
  output: { values: [report, comment-pending, comment-auto], default: report }
review_exclude:
  - { level: quick, output: comment-auto }
repos:
  zen: { full_name: o/zen, base_path: /tmp }
`))
	if err != nil {
		t.Fatal(err)
	}
	return cfg
}

func TestReviewPicker_hidesExcludedValues(t *testing.T) {
	cfg := excludeConfig(t)
	p := newReviewPicker("zen", 7, cfg.ReviewChoices, cfg.ReviewExclude)
	p.update(key("left")) // standard -> quick
	p.update(key("enter"))
	if want := []string{"report", "comment-pending"}; !reflect.DeepEqual(p.values, want) {
		t.Fatalf("output values after level=quick = %v, want %v", p.values, want)
	}
	if strings.Contains(p.view(), "comment-auto") {
		t.Errorf("view offers comment-auto after level=quick: %q", p.view())
	}
	p.update(key("left")) // wraps to comment-pending, never comment-auto
	if got := p.update(key("enter")); got != pickerDone {
		t.Fatalf("picker not done: %v", got)
	}
	if want := map[string]string{"level": "quick", "output": "comment-pending"}; !reflect.DeepEqual(p.picked, want) {
		t.Errorf("picked = %v, want %v", p.picked, want)
	}
}

func TestReviewPicker_keepsAllValuesWhenAllowed(t *testing.T) {
	cfg := excludeConfig(t)
	p := newReviewPicker("zen", 7, cfg.ReviewChoices, cfg.ReviewExclude)
	p.update(key("enter")) // level=standard
	if want := []string{"report", "comment-pending", "comment-auto"}; !reflect.DeepEqual(p.values, want) {
		t.Errorf("output values after level=standard = %v, want %v", p.values, want)
	}
}
