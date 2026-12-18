package review

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/mgreau/zen/internal/config"
)

// CommandTimeout bounds one review_command or cleanup_command run: long
// enough to pull a clone, create a worktree and start a session.
const CommandTimeout = 5 * time.Minute

// Session is what zen remembers about the review_command run for one PR:
// the session id the command reported, handed back as {session_id} on the
// next review or cleanup of that PR.
type Session struct {
	Repo      string            `json:"repo"` // owner/repo
	Number    int               `json:"number"`
	SessionID string            `json:"session_id"`
	Choices   map[string]string `json:"choices,omitempty"`
	UpdatedAt string            `json:"updated_at"`
}

// Key is the store key for a PR: owner/repo#number.
func Key(fullRepo string, number int) string {
	return fmt.Sprintf("%s#%d", fullRepo, number)
}

// PRURL is the GitHub URL of a pull request.
func PRURL(fullRepo string, number int) string {
	return fmt.Sprintf("https://github.com/%s/pull/%d", fullRepo, number)
}

// Placeholders returns the built-in placeholder values for a PR (see
// config.ReviewPlaceholders) merged with choices.
func Placeholders(fullRepo string, number int, sessionID string, choices map[string]string) map[string]string {
	values := make(map[string]string, len(choices)+4)
	for k, v := range choices {
		values[k] = v
	}
	values["full_name"] = fullRepo
	values["number"] = strconv.Itoa(number)
	values["url"] = PRURL(fullRepo, number)
	values["session_id"] = sessionID
	return values
}

// sessionsPath is ~/.zen/state/review_sessions.json.
func sessionsPath() string {
	return filepath.Join(config.StateDir(), "review_sessions.json")
}

// withSessionsLock runs fn while holding an flock beside the sessions file,
// so `zen review` and the watch daemon cannot lose each other's writes.
func withSessionsLock(fn func() error) error {
	if err := os.MkdirAll(config.StateDir(), 0o755); err != nil {
		return err
	}
	f, err := os.OpenFile(sessionsPath()+".lock", os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return fmt.Errorf("opening review sessions lock: %w", err)
	}
	defer f.Close()
	for {
		err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX)
		if err != syscall.EINTR {
			break
		}
	}
	if err != nil {
		return fmt.Errorf("locking review sessions: %w", err)
	}
	defer syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
	return fn()
}

// LoadSessions reads every stored session, keyed by Key. A missing file is
// an empty store.
func LoadSessions() (map[string]Session, error) {
	data, err := os.ReadFile(sessionsPath())
	if errors.Is(err, os.ErrNotExist) {
		return map[string]Session{}, nil
	}
	if err != nil {
		return nil, err
	}
	sessions := map[string]Session{}
	if len(bytes.TrimSpace(data)) == 0 {
		return sessions, nil
	}
	if err := json.Unmarshal(data, &sessions); err != nil {
		return nil, fmt.Errorf("reading %s: %w", sessionsPath(), err)
	}
	return sessions, nil
}

// LookupSession returns the stored session for a PR.
func LookupSession(fullRepo string, number int) (Session, bool, error) {
	sessions, err := LoadSessions()
	if err != nil {
		return Session{}, false, err
	}
	s, ok := sessions[Key(fullRepo, number)]
	return s, ok, nil
}

// SaveSession stores s, replacing any earlier session for the same PR.
func SaveSession(s Session) error {
	if s.UpdatedAt == "" {
		s.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	}
	return updateSessions(func(sessions map[string]Session) {
		sessions[Key(s.Repo, s.Number)] = s
	})
}

// DeleteSession forgets the stored session for a PR.
func DeleteSession(fullRepo string, number int) error {
	return updateSessions(func(sessions map[string]Session) {
		delete(sessions, Key(fullRepo, number))
	})
}

func updateSessions(change func(map[string]Session)) error {
	return withSessionsLock(func() error {
		sessions, err := LoadSessions()
		if err != nil {
			return err
		}
		change(sessions)
		data, err := json.MarshalIndent(sessions, "", "  ")
		if err != nil {
			return err
		}
		tmp := sessionsPath() + ".tmp"
		if err := os.WriteFile(tmp, append(data, '\n'), 0o644); err != nil {
			return err
		}
		return os.Rename(tmp, sessionsPath())
	})
}

// SortedSessions lists sessions ordered by key, for stable scans.
func SortedSessions(sessions map[string]Session) []Session {
	keys := make([]string, 0, len(sessions))
	for k := range sessions {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := make([]Session, len(keys))
	for i, k := range keys {
		out[i] = sessions[k]
	}
	return out
}

// RunCommand runs an expanded command line with sh -c. stderr goes to
// stderr as it is written; stdout is returned once the command exits. A
// non-zero exit is an error carrying the command's output.
func RunCommand(ctx context.Context, cmdline string, stderr io.Writer) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, CommandTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "sh", "-c", cmdline)
	var stdout, errBuf bytes.Buffer
	cmd.Stdout = &stdout
	if stderr == nil {
		stderr = io.Discard
	}
	cmd.Stderr = io.MultiWriter(stderr, &errBuf)
	err := cmd.Run()
	if err != nil {
		if ctx.Err() == context.DeadlineExceeded {
			return stdout.Bytes(), fmt.Errorf("command timed out after %s", CommandTimeout)
		}
		msg := strings.TrimSpace(errBuf.String())
		if msg == "" {
			msg = strings.TrimSpace(stdout.String())
		}
		if msg == "" {
			return stdout.Bytes(), err
		}
		return stdout.Bytes(), fmt.Errorf("%w: %s", err, msg)
	}
	return stdout.Bytes(), nil
}

// ParseSessionID reads the review_command stdout contract: the last
// non-empty line is a JSON object {"session_id": "..."}. It also returns
// stdout without that line, for showing to the user.
func ParseSessionID(stdout []byte) (id string, rest string, err error) {
	text := strings.TrimRight(string(stdout), "\n\r\t ")
	last := text
	if i := strings.LastIndexByte(text, '\n'); i >= 0 {
		last, rest = text[i+1:], text[:i]
	}
	var payload struct {
		SessionID *string `json:"session_id"`
	}
	if err := json.Unmarshal([]byte(strings.TrimSpace(last)), &payload); err != nil || payload.SessionID == nil {
		return "", text, fmt.Errorf(`review_command must print {"session_id": "..."} as its last line of output, got %q`, strings.TrimSpace(last))
	}
	return *payload.SessionID, rest, nil
}

// RunReviewCommand expands cfg.ReviewCommand for a PR, runs it, and stores
// the session id it reports. The stored id from an earlier run is passed as
// {session_id}. It returns the stored session and the command's stdout
// without the JSON line.
func RunReviewCommand(ctx context.Context, cfg *config.Config, fullRepo string, number int, picked map[string]string, stderr io.Writer) (Session, string, error) {
	if cfg.ReviewCommand == "" {
		return Session{}, "", errors.New("review_command is not set")
	}
	choices, err := cfg.ReviewChoices.Resolve(picked)
	if err != nil {
		return Session{}, "", err
	}
	if err := cfg.ReviewExclude.Check(cfg.ReviewChoices, choices); err != nil {
		return Session{}, "", err
	}
	prev, _, err := LookupSession(fullRepo, number)
	if err != nil {
		return Session{}, "", err
	}
	cmdline := config.ExpandCommand(cfg.ReviewCommand, Placeholders(fullRepo, number, prev.SessionID, choices))
	out, err := RunCommand(ctx, cmdline, stderr)
	if err != nil {
		return Session{}, strings.TrimSpace(string(out)), fmt.Errorf("review_command: %w", err)
	}
	id, rest, err := ParseSessionID(out)
	if err != nil {
		return Session{}, rest, err
	}
	s := Session{Repo: fullRepo, Number: number, SessionID: id, Choices: choices}
	if err := SaveSession(s); err != nil {
		return s, rest, fmt.Errorf("storing session for %s: %w", Key(fullRepo, number), err)
	}
	return s, rest, nil
}
