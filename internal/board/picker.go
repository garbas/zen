package board

import (
	"fmt"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/mgreau/zen/internal/config"
)

// reviewPicker is the board's `V` flow: one step per review_choices entry,
// in config order. Each step starts on the choice's default, so Enter keeps
// it; Esc cancels the whole review.
type reviewPicker struct {
	repo    string
	number  int
	choices config.ReviewChoices
	step    int
	cursor  int
	picked  map[string]string
}

func newReviewPicker(repo string, number int, choices config.ReviewChoices) *reviewPicker {
	p := &reviewPicker{repo: repo, number: number, choices: choices, picked: map[string]string{}}
	p.cursor = p.defaultIndex()
	return p
}

// defaultIndex is the position of the current step's default value.
func (p *reviewPicker) defaultIndex() int {
	choice := p.choices[p.step]
	for i, v := range choice.Values {
		if v == choice.Default {
			return i
		}
	}
	return 0
}

// pickerResult is what a key press did to the picker.
type pickerResult int

const (
	pickerOpen     pickerResult = iota // still asking
	pickerDone                         // every step answered; launch
	pickerCanceled                     // Esc
)

// update applies one key press.
func (p *reviewPicker) update(msg tea.KeyMsg) pickerResult {
	values := p.choices[p.step].Values
	switch msg.String() {
	case "esc", "q":
		return pickerCanceled
	case "left", "up", "h", "k", "shift+tab":
		p.cursor = (p.cursor - 1 + len(values)) % len(values)
	case "right", "down", "l", "j", "tab":
		p.cursor = (p.cursor + 1) % len(values)
	case "enter":
		p.picked[p.choices[p.step].Name] = values[p.cursor]
		p.step++
		if p.step == len(p.choices) {
			return pickerDone
		}
		p.cursor = p.defaultIndex()
	}
	return pickerOpen
}

// view renders the current step: the choice name, its values with the
// cursor's one highlighted, and what was already picked.
func (p *reviewPicker) view() string {
	choice := p.choices[p.step]
	var b strings.Builder
	fmt.Fprintf(&b, "Review #%d (%d/%d) %s: ", p.number, p.step+1, len(p.choices), choice.Name)
	for i, v := range choice.Values {
		if i > 0 {
			b.WriteString(" ")
		}
		if i == p.cursor {
			b.WriteString(pickerSelectedStyle.Render("[" + v + "]"))
		} else {
			b.WriteString(" " + v + " ")
		}
	}
	if p.step > 0 {
		var done []string
		for _, c := range p.choices[:p.step] {
			done = append(done, c.Name+"="+p.picked[c.Name])
		}
		b.WriteString(dimStyle.Render("  (" + strings.Join(done, " ") + ")"))
	}
	return b.String()
}
