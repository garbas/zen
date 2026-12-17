package reconciler

import (
	"context"
	"fmt"
	"os"
	"strings"
	"time"

	"chainguard.dev/driftlessaf/workqueue"
	"github.com/mgreau/zen/internal/config"
	ghpkg "github.com/mgreau/zen/internal/github"
	"github.com/mgreau/zen/internal/review"
)

// cleanupReviewSession runs cleanup_command for a PR that review_command
// started a session for, once the PR is merged (cleanup_after_merge ago) or
// closed, then forgets the stored session. Zen owns no worktree for such a
// PR: the command cleans up whatever review_command created. Nothing
// happens when cleanup_command is unset or no session is stored. A failing
// command keeps the session, so the next attempt runs it again.
func (r *CleanupReconciler) cleanupReviewSession(ctx context.Context, repo string, prNumber int, label string) error {
	if r.cfg.CleanupCommand == "" {
		return nil
	}
	fullRepo := r.cfg.RepoFullName(repo)
	s, ok, err := review.LookupSession(fullRepo, prNumber)
	if err != nil {
		return fmt.Errorf("reading review sessions: %w", err)
	}
	if !ok {
		return nil
	}

	lookup, err := r.lookup(ctx)
	if err != nil {
		return fmt.Errorf("GitHub client: %w", err)
	}
	info, err := lookup(ctx, fullRepo, prNumber)
	if err != nil {
		return fmt.Errorf("fetch PR merge state: %w", err)
	}
	if !reviewDone(info, r.cfg.Watch.CleanupAfterMergeDuration(), time.Now()) {
		logf("cleanup_command skipped for %s: PR is %s", label, info.State)
		return nil
	}

	cmdline := config.ExpandCommand(r.cfg.CleanupCommand, review.Placeholders(fullRepo, prNumber, s.SessionID, s.Choices))
	run := r.runCommand
	if run == nil {
		run = func(ctx context.Context, cmdline string) ([]byte, error) {
			return review.RunCommand(ctx, cmdline, os.Stderr)
		}
	}
	out, err := run(ctx, cmdline)
	if msg := strings.TrimSpace(string(out)); msg != "" {
		logf("cleanup_command for %s: %s", label, msg)
	}
	if err != nil {
		return fmt.Errorf("cleanup_command for %s: %w", label, err)
	}
	if err := review.DeleteSession(fullRepo, prNumber); err != nil {
		return fmt.Errorf("forgetting review session for %s: %w", label, err)
	}
	logf("cleanup_command done for %s", label)
	return nil
}

// reviewDone reports whether a reviewed PR is finished: closed without
// merging, or merged at least after ago.
func reviewDone(info *ghpkg.PRMergeInfo, after time.Duration, now time.Time) bool {
	if info == nil {
		return false
	}
	return info.State == "CLOSED" || mergedFor(info, after, now)
}

// ScanReviewSessions queues cleanup for every PR with a session stored by
// review_command that is closed, or merged at least cleanupAfterMerge ago.
// It does nothing unless cleanup_command is set.
func ScanReviewSessions(ctx context.Context, cfg *config.Config, queue workqueue.Interface, cleanupAfterMerge time.Duration) {
	if cfg.CleanupCommand == "" {
		return
	}
	ghClient, err := ghpkg.NewClient(ctx)
	if err != nil {
		logf("Error creating GitHub client for review session scan: %v", err)
		return
	}
	scanReviewSessions(ctx, cfg, queue, ghClient.GetPRMergeInfo, cleanupAfterMerge, time.Now())
}

func scanReviewSessions(ctx context.Context, cfg *config.Config, queue workqueue.Interface, lookup prMergeInfoFunc, cleanupAfterMerge time.Duration, now time.Time) {
	sessions, err := review.LoadSessions()
	if err != nil {
		logf("Error reading review sessions for cleanup scan: %v", err)
		return
	}
	for _, s := range review.SortedSessions(sessions) {
		repo, ok := cfg.ConfiguredRepo(s.Repo)
		if !ok {
			continue // the cleanup queue keys on configured short names
		}
		info, err := lookup(ctx, s.Repo, s.Number)
		if err != nil {
			continue // skip on API error, try next cycle
		}
		if !reviewDone(info, cleanupAfterMerge, now) {
			continue
		}
		if err := queue.Queue(ctx, MakePRKey(repo, s.Number), workqueue.Options{}); err != nil {
			logf("Error queuing cleanup for %s PR #%d: %v", repo, s.Number, err)
		}
	}
}
