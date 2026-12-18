package config

import (
	"reflect"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

const reviewConfigYAML = `
review_command: >-
  launch --repo {full_name} --number {number} --url {url}
  --kind {kind} --level {level} --session {session_id}
review_choices:
  level:  { values: [quick, standard, deep], default: standard }
  kind:   { values: [code, spec, security] }
`

func TestParse_reviewChoicesKeepOrderAndDefaults(t *testing.T) {
	cfg, err := Parse([]byte(reviewConfigYAML))
	if err != nil {
		t.Fatal(err)
	}
	if got, want := cfg.ReviewChoices.Names(), []string{"level", "kind"}; !reflect.DeepEqual(got, want) {
		t.Errorf("names = %v, want %v (file order)", got, want)
	}
	if got, want := cfg.ReviewChoices.Defaults(), map[string]string{"level": "standard", "kind": "code"}; !reflect.DeepEqual(got, want) {
		t.Errorf("defaults = %v, want %v (missing default is the first value)", got, want)
	}
}

func TestParse_reviewCommandUnsetIsValid(t *testing.T) {
	cfg, err := ParseStrict([]byte("agent: claude\n"))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.ReviewCommand != "" || len(cfg.ReviewChoices) != 0 {
		t.Errorf("review settings = %q %v, want empty", cfg.ReviewCommand, cfg.ReviewChoices)
	}
}

func TestParse_reviewConfigErrors(t *testing.T) {
	tests := []struct {
		name string
		yaml string
		want string
	}{
		{
			name: "unknown placeholder",
			yaml: "review_command: launch {numbr}\n",
			want: "unknown placeholder {numbr}",
		},
		{
			name: "default not in values",
			yaml: "review_choices:\n  kind: { values: [code], default: docs }\n",
			want: `default "docs" is not one of its values`,
		},
		{
			name: "no values",
			yaml: "review_choices:\n  kind: { default: code }\n",
			want: "values must list at least one value",
		},
		{
			name: "built-in name",
			yaml: "review_choices:\n  url: { values: [a] }\n",
			want: "built-in placeholder",
		},
		{
			name: "bad name",
			yaml: "review_choices:\n  Kind: { values: [a] }\n",
			want: "must be lowercase",
		},
		{
			name: "not a mapping",
			yaml: "review_choices: [kind]\n",
			want: "must be a mapping",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Parse([]byte(tt.yaml))
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("Parse error = %v, want it to contain %q", err, tt.want)
			}
		})
	}
}

func TestReviewChoicesResolve(t *testing.T) {
	cfg, err := Parse([]byte(reviewConfigYAML))
	if err != nil {
		t.Fatal(err)
	}
	got, err := cfg.ReviewChoices.Resolve(map[string]string{"kind": "spec"})
	if err != nil {
		t.Fatal(err)
	}
	if want := map[string]string{"level": "standard", "kind": "spec"}; !reflect.DeepEqual(got, want) {
		t.Errorf("Resolve = %v, want %v", got, want)
	}
	if _, err := cfg.ReviewChoices.Resolve(map[string]string{"kind": "rust"}); err == nil {
		t.Error("Resolve accepted a value the choice does not list")
	}
	if _, err := cfg.ReviewChoices.Resolve(map[string]string{"speed": "fast"}); err == nil {
		t.Error("Resolve accepted an unknown choice")
	}
}

func TestReviewChoicesRoundTrip(t *testing.T) {
	cfg, err := Parse([]byte(reviewConfigYAML))
	if err != nil {
		t.Fatal(err)
	}
	again, err := Parse([]byte(mustMarshal(t, cfg)))
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(again.ReviewChoices, cfg.ReviewChoices) {
		t.Errorf("round trip = %+v, want %+v", again.ReviewChoices, cfg.ReviewChoices)
	}
	if !cfg.Equivalent(again) {
		t.Error("round-tripped config is not Equivalent")
	}
}

func TestExpandCommand(t *testing.T) {
	values := map[string]string{
		"full_name":  "owner/repo",
		"number":     "42",
		"url":        "https://github.com/owner/repo/pull/42",
		"session_id": "",
		"kind":       "it's; rm -rf ~",
	}
	got := ExpandCommand("launch {full_name} {number} {url} --session {session_id} --kind {kind} {unset}", values)
	want := `launch owner/repo 42 https://github.com/owner/repo/pull/42 --session '' --kind 'it'\''s; rm -rf ~' ''`
	if got != want {
		t.Errorf("ExpandCommand =\n  %s\nwant\n  %s", got, want)
	}
}

func TestShellQuote(t *testing.T) {
	tests := map[string]string{
		"code":          "code",
		"":              "''",
		"a b":           "'a b'",
		"$(id)":         "'$(id)'",
		"o'k":           `'o'\''k'`,
		"owner/repo#12": "'owner/repo#12'",
	}
	for in, want := range tests {
		if got := ShellQuote(in); got != want {
			t.Errorf("ShellQuote(%q) = %s, want %s", in, got, want)
		}
	}
}

func mustMarshal(t *testing.T, cfg *Config) string {
	t.Helper()
	data, err := yaml.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestParse_cleanupCommandPlaceholders(t *testing.T) {
	ok := "cleanup_command: cleanup {full_name} {number} {session_id} {kind}\nreview_choices:\n  kind: { values: [code] }\n"
	if _, err := Parse([]byte(ok)); err != nil {
		t.Errorf("cleanup_command with built-in and choice placeholders: %v", err)
	}
	if _, err := Parse([]byte("cleanup_command: cleanup {sesion_id}\n")); err == nil || !strings.Contains(err.Error(), "cleanup_command") {
		t.Errorf("typo in cleanup_command: err = %v, want a cleanup_command error", err)
	}
}

const excludeYAML = `
review_command: launch {level} {output}
review_choices:
  level:  { values: [quick, standard], default: standard }
  output: { values: [report, comment-auto], default: report }
repos:
  zen: { full_name: o/zen, base_path: /tmp }
`

func TestReviewExclude_validate(t *testing.T) {
	for name, tc := range map[string]struct {
		exclude string
		wantErr string
	}{
		"ok":               {exclude: "[{level: quick, output: comment-auto}]"},
		"unknown choice":   {exclude: "[{lvl: quick}]", wantErr: `unknown review choice "lvl"`},
		"unknown value":    {exclude: "[{level: fast}]", wantErr: `level="fast" must be one of`},
		"empty entry":      {exclude: "[{}]", wantErr: "must map at least one choice"},
		"defaults blocked": {exclude: "[{level: standard, output: report}]", wantErr: "review_choices defaults"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := Parse([]byte(excludeYAML + "review_exclude: " + tc.exclude + "\n"))
			if tc.wantErr == "" {
				if err != nil {
					t.Fatalf("Parse: %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("Parse error = %v, want containing %q", err, tc.wantErr)
			}
		})
	}
}

func TestReviewExclude_checkAndAllowed(t *testing.T) {
	cfg, err := Parse([]byte(excludeYAML + "review_exclude: [{level: quick, output: comment-auto}]\n"))
	if err != nil {
		t.Fatal(err)
	}
	bad := map[string]string{"level": "quick", "output": "comment-auto"}
	err = cfg.ReviewExclude.Check(cfg.ReviewChoices, bad)
	if err == nil || !strings.Contains(err.Error(), "level=quick output=comment-auto") {
		t.Errorf("Check(%v) = %v, want excluded error", bad, err)
	}
	if err := cfg.ReviewExclude.Check(cfg.ReviewChoices, cfg.ReviewChoices.Defaults()); err != nil {
		t.Errorf("Check(defaults) = %v", err)
	}
	got := cfg.ReviewChoices.Allowed(cfg.ReviewExclude, map[string]string{"level": "quick"}, "output")
	if want := []string{"report"}; !reflect.DeepEqual(got, want) {
		t.Errorf("Allowed(output | level=quick) = %v, want %v", got, want)
	}
}

func TestReviewChoices_allowedAvoidsDeadEnds(t *testing.T) {
	// Every output is excluded with quick, so quick is never offered.
	cfg, err := Parse([]byte(excludeYAML + "review_exclude: [{level: quick, output: report}, {level: quick, output: comment-auto}]\n"))
	if err != nil {
		t.Fatal(err)
	}
	got := cfg.ReviewChoices.Allowed(cfg.ReviewExclude, map[string]string{}, "level")
	if want := []string{"standard"}; !reflect.DeepEqual(got, want) {
		t.Errorf("Allowed(level) = %v, want %v", got, want)
	}
}
