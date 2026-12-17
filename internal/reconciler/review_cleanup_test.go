package reconciler

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"chainguard.dev/driftlessaf/workqueue"
	"chainguard.dev/driftlessaf/workqueue/inmem"
	"github.com/mgreau/zen/internal/config"
	ghpkg "github.com/mgreau/zen/internal/github"
	"github.com/mgreau/zen/internal/review"
)

// reviewSessionConfig returns a config with review_command and
// cleanup_command set and stores a session for each given PR of example/mono.
func reviewSessionConfig(t *testing.T, prs ...int) *config.Config {
	t.Helper()
	t.Setenv("ZEN_HOME", t.TempDir())
	cfg, err := config.Parse([]byte(`
repos:
  mono: { full_name: example/mono, base_path: /nonexistent }
review_command: launch {full_name} {number}
cleanup_command: cleanup --repo {full_name} --number {number} --session {session_id} --kind {kind}
review_choices:
  kind: { values: [code, spec] }
`))
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range prs {
		s := review.Session{Repo: "example/mono", Number: n, SessionID: fmt.Sprintf("deck-%d", n), Choices: map[string]string{"kind": "spec"}}
		if err := review.SaveSession(s); err != nil {
			t.Fatal(err)
		}
	}
	return cfg
}

func queuedKeys(t *testing.T, queue workqueue.Interface) []string {
	t.Helper()
	_, queued, _, err := queue.Enumerate(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var keys []string
	for _, k := range queued {
		keys = append(keys, k.Name())
	}
	return keys
}

func TestScanReviewSessions(t *testing.T) {
	cfg := reviewSessionConfig(t, 1, 2, 3, 4)
	// A session in a repo that is no longer configured is left alone.
	if err := review.SaveSession(review.Session{Repo: "other/repo", Number: 9, SessionID: "x"}); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	prs := map[int]ghpkg.PRMergeInfo{
		1: {State: "MERGED", MergedAt: now.Add(-30 * time.Minute)}, // too recent
		2: {State: "MERGED", MergedAt: now.Add(-2 * time.Hour)},
		3: {State: "OPEN"},
		4: {State: "CLOSED"},
	}
	lookup := func(_ context.Context, fullRepo string, n int) (*ghpkg.PRMergeInfo, error) {
		if fullRepo != "example/mono" {
			t.Errorf("looked up %s#%d, want only example/mono", fullRepo, n)
		}
		info := prs[n]
		return &info, nil
	}
	queue := inmem.NewWorkQueue(10)
	scanReviewSessions(context.Background(), cfg, queue, lookup, time.Hour, now)

	keys := queuedKeys(t, queue)
	if strings.Join(keys, ",") != "mono:2,mono:4" && strings.Join(keys, ",") != "mono:4,mono:2" {
		t.Errorf("queued %v, want mono:2 and mono:4", keys)
	}
}

func TestScanReviewSessions_noCleanupCommand(t *testing.T) {
	cfg := reviewSessionConfig(t, 1)
	cfg.CleanupCommand = ""
	queue := inmem.NewWorkQueue(10)
	ScanReviewSessions(context.Background(), cfg, queue, time.Hour)
	if keys := queuedKeys(t, queue); len(keys) != 0 {
		t.Errorf("queued %v with cleanup_command unset", keys)
	}
}

func TestCleanupReconcile_runsCleanupCommand(t *testing.T) {
	cfg := reviewSessionConfig(t, 7)
	rec := NewCleanupReconciler(cfg)
	rec.prMergeInfo = func(context.Context, string, int) (*ghpkg.PRMergeInfo, error) {
		return &ghpkg.PRMergeInfo{State: "CLOSED"}, nil
	}
	var ran []string
	rec.runCommand = func(_ context.Context, cmdline string) ([]byte, error) {
		ran = append(ran, cmdline)
		return []byte("archived\n"), nil
	}

	if err := rec.Reconcile(context.Background(), "mono:7", workqueue.Options{}); err != nil {
		t.Fatal(err)
	}
	want := "cleanup --repo example/mono --number 7 --session deck-7 --kind spec"
	if len(ran) != 1 || ran[0] != want {
		t.Errorf("ran %q, want [%q]", ran, want)
	}
	if _, ok, _ := review.LookupSession("example/mono", 7); ok {
		t.Error("session still stored after a successful cleanup_command")
	}
}

func TestCleanupReconcile_cleanupCommandFailureKeepsSession(t *testing.T) {
	cfg := reviewSessionConfig(t, 7)
	rec := NewCleanupReconciler(cfg)
	rec.prMergeInfo = func(context.Context, string, int) (*ghpkg.PRMergeInfo, error) {
		return &ghpkg.PRMergeInfo{State: "MERGED", MergedAt: time.Now().Add(-2 * time.Hour)}, nil
	}
	rec.runCommand = func(context.Context, string) ([]byte, error) {
		return nil, errors.New("worktree is dirty")
	}

	err := rec.Reconcile(context.Background(), "mono:7", workqueue.Options{})
	if err == nil || !strings.Contains(err.Error(), "worktree is dirty") {
		t.Fatalf("err = %v, want the command's failure (so it retries)", err)
	}
	if _, ok, _ := review.LookupSession("example/mono", 7); !ok {
		t.Error("session forgotten after a failed cleanup_command")
	}
}

func TestCleanupReconcile_openPRSkipsCleanupCommand(t *testing.T) {
	cfg := reviewSessionConfig(t, 7)
	rec := NewCleanupReconciler(cfg)
	rec.prMergeInfo = func(context.Context, string, int) (*ghpkg.PRMergeInfo, error) {
		return &ghpkg.PRMergeInfo{State: "OPEN"}, nil
	}
	rec.runCommand = func(context.Context, string) ([]byte, error) {
		t.Fatal("cleanup_command ran for an open PR")
		return nil, nil
	}
	if err := rec.Reconcile(context.Background(), "mono:7", workqueue.Options{}); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := review.LookupSession("example/mono", 7); !ok {
		t.Error("session forgotten for an open PR")
	}
}
