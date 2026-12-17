package review

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/mgreau/zen/internal/config"
)

func TestParseSessionID(t *testing.T) {
	tests := []struct {
		name     string
		stdout   string
		wantID   string
		wantRest string
		wantErr  bool
	}{
		{name: "only json", stdout: `{"session_id": "abc"}` + "\n", wantID: "abc"},
		{name: "log lines first", stdout: "pulled\ncreated worktree\n" + `{"session_id": "abc"}` + "\n\n", wantID: "abc", wantRest: "pulled\ncreated worktree"},
		{name: "empty id is allowed", stdout: `{"session_id": ""}`, wantID: ""},
		{name: "no json", stdout: "started\n", wantErr: true},
		{name: "json without key", stdout: `{"id": "abc"}`, wantErr: true},
		{name: "nothing", stdout: "", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			id, rest, err := ParseSessionID([]byte(tt.stdout))
			if (err != nil) != tt.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, tt.wantErr)
			}
			if tt.wantErr {
				return
			}
			if id != tt.wantID || rest != tt.wantRest {
				t.Errorf("ParseSessionID = (%q, %q), want (%q, %q)", id, rest, tt.wantID, tt.wantRest)
			}
		})
	}
}

func TestSessionStoreRoundTrip(t *testing.T) {
	t.Setenv("ZEN_HOME", t.TempDir())

	if _, ok, err := LookupSession("o/r", 1); err != nil || ok {
		t.Fatalf("empty store lookup = %v, %v", ok, err)
	}
	if err := SaveSession(Session{Repo: "o/r", Number: 1, SessionID: "s1"}); err != nil {
		t.Fatal(err)
	}
	if err := SaveSession(Session{Repo: "o/other", Number: 1, SessionID: "s2"}); err != nil {
		t.Fatal(err)
	}
	s, ok, err := LookupSession("o/r", 1)
	if err != nil || !ok || s.SessionID != "s1" || s.UpdatedAt == "" {
		t.Fatalf("lookup = %+v, %v, %v", s, ok, err)
	}
	if err := DeleteSession("o/r", 1); err != nil {
		t.Fatal(err)
	}
	all, err := LoadSessions()
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := all[Key("o/r", 1)]; ok || len(all) != 1 {
		t.Errorf("after delete store = %v, want only o/other#1", all)
	}
}

// fakeCommand writes a script that records its argv, one per line, and
// prints the given stdout.
func fakeCommand(t *testing.T, stdout string) (script, argsFile string) {
	t.Helper()
	dir := t.TempDir()
	argsFile = filepath.Join(dir, "args")
	script = filepath.Join(dir, "launch")
	body := "#!/bin/sh\nfor a in \"$@\"; do printf '%s\\n' \"$a\" >> '" + argsFile + "'; done\nprintf '%s\\n' '" + stdout + "'\n"
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	return script, argsFile
}

func readArgs(t *testing.T, path string) []string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return strings.Split(strings.TrimSuffix(string(data), "\n"), "\n")
}

func TestRunReviewCommand_storesSessionAndPassesItBack(t *testing.T) {
	t.Setenv("ZEN_HOME", t.TempDir())
	script, argsFile := fakeCommand(t, `{"session_id": "deck-7"}`)
	cfg, err := config.Parse([]byte(`
review_command: ` + script + ` {full_name} {number} {url} {kind} {session_id}
review_choices:
  kind: { values: [code, "spec review"], default: code }
`))
	if err != nil {
		t.Fatal(err)
	}

	s, _, err := RunReviewCommand(context.Background(), cfg, "o/r", 5, map[string]string{"kind": "spec review"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if s.SessionID != "deck-7" || s.Choices["kind"] != "spec review" {
		t.Errorf("session = %+v", s)
	}
	want := []string{"o/r", "5", "https://github.com/o/r/pull/5", "spec review", ""}
	if got := readArgs(t, argsFile); !reflect.DeepEqual(got, want) {
		t.Errorf("first run argv = %q, want %q", got, want)
	}

	// The second run gets the stored id back as {session_id}.
	if err := os.Remove(argsFile); err != nil {
		t.Fatal(err)
	}
	if _, _, err := RunReviewCommand(context.Background(), cfg, "o/r", 5, nil, nil); err != nil {
		t.Fatal(err)
	}
	want = []string{"o/r", "5", "https://github.com/o/r/pull/5", "code", "deck-7"}
	if got := readArgs(t, argsFile); !reflect.DeepEqual(got, want) {
		t.Errorf("second run argv = %q, want %q", got, want)
	}
}

func TestRunReviewCommand_failureStoresNothing(t *testing.T) {
	t.Setenv("ZEN_HOME", t.TempDir())
	cfg, err := config.Parse([]byte("review_command: echo no such repo >&2; exit 1\n"))
	if err != nil {
		t.Fatal(err)
	}
	_, _, err = RunReviewCommand(context.Background(), cfg, "o/r", 5, nil, nil)
	if err == nil || !strings.Contains(err.Error(), "no such repo") {
		t.Fatalf("err = %v, want the command's stderr", err)
	}
	if _, ok, _ := LookupSession("o/r", 5); ok {
		t.Error("a failed run stored a session")
	}
}

func TestRunReviewCommand_rejectsUnknownChoice(t *testing.T) {
	t.Setenv("ZEN_HOME", t.TempDir())
	cfg, err := config.Parse([]byte("review_command: \"true\"\n"))
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := RunReviewCommand(context.Background(), cfg, "o/r", 5, map[string]string{"kind": "code"}, nil); err == nil {
		t.Fatal("expected an error for a choice review_choices does not define")
	}
}
