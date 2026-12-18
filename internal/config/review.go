package config

import (
	"fmt"
	"regexp"
	"strings"

	"gopkg.in/yaml.v3"
)

// ReviewPlaceholders are the placeholders zen fills in every command
// template (review_command and friends), whatever review_choices holds:
//
//	{full_name}   owner/repo
//	{number}      the PR number
//	{url}         the PR's GitHub URL
//	{session_id}  the session id stored for the PR, or empty
var ReviewPlaceholders = []string{"full_name", "number", "url", "session_id"}

// ReviewChoice is one review_choices entry: a named option with the values
// the board's picker offers and the one `v` uses.
type ReviewChoice struct {
	Name    string   `yaml:"-"`
	Values  []string `yaml:"values"`
	Default string   `yaml:"default"`
}

// ReviewChoices is review_choices in the order the config file lists them.
// YAML mappings have no order in Go, so it decodes the mapping node itself:
// the board's picker asks one step per choice, in this order.
type ReviewChoices []ReviewChoice

// UnmarshalYAML decodes a mapping of choice name to {values, default},
// keeping the file's order.
func (c *ReviewChoices) UnmarshalYAML(n *yaml.Node) error {
	if n.Kind != yaml.MappingNode {
		return fmt.Errorf("review_choices: line %d: must be a mapping of name to {values, default}", n.Line)
	}
	out := make(ReviewChoices, 0, len(n.Content)/2)
	for i := 0; i+1 < len(n.Content); i += 2 {
		var choice ReviewChoice
		if err := n.Content[i+1].Decode(&choice); err != nil {
			return fmt.Errorf("review_choices.%s: %w", n.Content[i].Value, err)
		}
		choice.Name = n.Content[i].Value
		out = append(out, choice)
	}
	*c = out
	return nil
}

// MarshalYAML writes the choices back as an ordered mapping.
func (c ReviewChoices) MarshalYAML() (any, error) {
	n := &yaml.Node{Kind: yaml.MappingNode}
	for _, choice := range c {
		var v yaml.Node
		if err := v.Encode(choice); err != nil {
			return nil, err
		}
		n.Content = append(n.Content, &yaml.Node{Kind: yaml.ScalarNode, Value: choice.Name}, &v)
	}
	return n, nil
}

// Names lists the choice names in order.
func (c ReviewChoices) Names() []string {
	names := make([]string, len(c))
	for i, choice := range c {
		names[i] = choice.Name
	}
	return names
}

// Defaults maps every choice to its default value.
func (c ReviewChoices) Defaults() map[string]string {
	out := make(map[string]string, len(c))
	for _, choice := range c {
		out[choice.Name] = choice.Default
	}
	return out
}

// Resolve returns the value of every choice: the one in picked when given,
// the default otherwise. A picked name zen does not know, or a value the
// choice does not list, is an error.
func (c ReviewChoices) Resolve(picked map[string]string) (map[string]string, error) {
	out := c.Defaults()
	for name, value := range picked {
		choice, ok := c.find(name)
		if !ok {
			return nil, fmt.Errorf("unknown review choice %q (review_choices has: %s)", name, strings.Join(c.Names(), ", "))
		}
		if !contains(choice.Values, value) {
			return nil, fmt.Errorf("review choice %s=%q: must be one of %s", name, value, strings.Join(choice.Values, ", "))
		}
		out[name] = value
	}
	return out, nil
}

func (c ReviewChoices) find(name string) (ReviewChoice, bool) {
	for _, choice := range c {
		if choice.Name == name {
			return choice, true
		}
	}
	return ReviewChoice{}, false
}

// ReviewExclude is review_exclude: choice combinations review_command must
// never get. Each entry maps choice names to values, and a review whose
// choices match every pair of an entry is excluded. The board's picker
// leaves out values that would lead only to excluded combinations, and
// `zen review --choice` refuses them.
type ReviewExclude []map[string]string

// matches reports whether values holds every pair of some entry. A choice
// missing from values matches nothing, so a partial pick is excluded only
// when an entry is fully decided by it.
func (x ReviewExclude) matches(values map[string]string) bool {
	for _, entry := range x {
		hit := true
		for name, value := range entry {
			if got, ok := values[name]; !ok || got != value {
				hit = false
				break
			}
		}
		if hit {
			return true
		}
	}
	return false
}

// Check returns an error when the resolved choices are excluded.
func (x ReviewExclude) Check(c ReviewChoices, values map[string]string) error {
	if !x.matches(values) {
		return nil
	}
	pairs := make([]string, 0, len(c))
	for _, name := range c.Names() {
		pairs = append(pairs, name+"="+values[name])
	}
	return fmt.Errorf("review choices %s are excluded by review_exclude", strings.Join(pairs, " "))
}

// validate checks that every entry names known choices and values, and
// that the defaults (what `v` runs) are not excluded.
func (x ReviewExclude) validate(c ReviewChoices) error {
	for i, entry := range x {
		if len(entry) == 0 {
			return fmt.Errorf("review_exclude[%d]: must map at least one choice to a value", i)
		}
		for name, value := range entry {
			choice, ok := c.find(name)
			if !ok {
				return fmt.Errorf("review_exclude[%d]: unknown review choice %q (review_choices has: %s)", i, name, strings.Join(c.Names(), ", "))
			}
			if !contains(choice.Values, value) {
				return fmt.Errorf("review_exclude[%d]: %s=%q must be one of %s", i, name, value, strings.Join(choice.Values, ", "))
			}
		}
	}
	if err := x.Check(c, c.Defaults()); err != nil {
		return fmt.Errorf("review_choices defaults: %w", err)
	}
	return nil
}

// Allowed lists the values of choice name, in order, that still leave at
// least one complete combination review_exclude allows, given the choices
// already picked. The picker offers only these, so it never reaches an
// excluded combination or a dead end.
func (c ReviewChoices) Allowed(x ReviewExclude, picked map[string]string, name string) []string {
	choice, ok := c.find(name)
	if !ok {
		return nil
	}
	var out []string
	for _, value := range choice.Values {
		next := make(map[string]string, len(picked)+1)
		for k, v := range picked {
			next[k] = v
		}
		next[name] = value
		if c.completable(x, next) {
			out = append(out, value)
		}
	}
	return out
}

// completable reports whether values can be extended with the choices it
// lacks into a combination review_exclude allows.
func (c ReviewChoices) completable(x ReviewExclude, values map[string]string) bool {
	if x.matches(values) {
		return false
	}
	for _, choice := range c {
		if _, ok := values[choice.Name]; ok {
			continue
		}
		for _, value := range choice.Values {
			values[choice.Name] = value
			if c.completable(x, values) {
				delete(values, choice.Name)
				return true
			}
		}
		delete(values, choice.Name)
		return false
	}
	return true
}

// placeholderName is what a placeholder and so a choice name may look like.
var placeholderName = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)

// placeholderRef finds {name} references in a command template.
var placeholderRef = regexp.MustCompile(`\{([a-z][a-z0-9_]*)\}`)

// validate checks every choice and fills in a missing default with the
// first value.
func (c ReviewChoices) validate() error {
	seen := make(map[string]bool, len(c))
	for i := range c {
		choice := &c[i]
		if !placeholderName.MatchString(choice.Name) {
			return fmt.Errorf("review_choices: name %q must be lowercase letters, digits or '_', starting with a letter", choice.Name)
		}
		if contains(ReviewPlaceholders, choice.Name) {
			return fmt.Errorf("review_choices: %q is a built-in placeholder and cannot be a choice", choice.Name)
		}
		if seen[choice.Name] {
			return fmt.Errorf("review_choices: %q is listed twice", choice.Name)
		}
		seen[choice.Name] = true
		if len(choice.Values) == 0 {
			return fmt.Errorf("review_choices.%s: values must list at least one value", choice.Name)
		}
		if choice.Default == "" {
			choice.Default = choice.Values[0]
		}
		if !contains(choice.Values, choice.Default) {
			return fmt.Errorf("review_choices.%s: default %q is not one of its values (%s)", choice.Name, choice.Default, strings.Join(choice.Values, ", "))
		}
	}
	return nil
}

// ValidateCommandTemplate reports a {placeholder} in tmpl that is neither
// built in nor a review choice, so a typo such as {numbr} fails at load
// instead of reaching the command as literal text. key names the config key
// in the error.
func ValidateCommandTemplate(key, tmpl string, choices []string) error {
	for _, m := range placeholderRef.FindAllStringSubmatch(tmpl, -1) {
		if !contains(ReviewPlaceholders, m[1]) && !contains(choices, m[1]) {
			return fmt.Errorf("%s: unknown placeholder {%s} (known: %s)", key, m[1], strings.Join(append(append([]string{}, ReviewPlaceholders...), choices...), ", "))
		}
	}
	return nil
}

// ExpandCommand fills every {name} placeholder in tmpl from values, each
// value shell-quoted, so a value can never add words or commands to the
// line. A placeholder missing from values expands to a quoted empty
// string.
func ExpandCommand(tmpl string, values map[string]string) string {
	return placeholderRef.ReplaceAllStringFunc(tmpl, func(ref string) string {
		return ShellQuote(values[ref[1:len(ref)-1]])
	})
}

// shellSafe matches a word sh reads back unchanged without quotes.
var shellSafe = regexp.MustCompile(`^[A-Za-z0-9_@%+=:,./-]+$`)

// ShellQuote quotes s for sh: as is when every character is safe, otherwise
// in single quotes, with each embedded single quote written as '\”.
func ShellQuote(s string) string {
	if shellSafe.MatchString(s) {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}
