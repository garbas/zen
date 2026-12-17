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
