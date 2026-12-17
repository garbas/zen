package board

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"time"

	"github.com/mgreau/zen/internal/config"
	"github.com/mgreau/zen/internal/review"
)

// launchTimeout bounds a single `zen review` launch triggered from the
// board — enough time to create a worktree and open a terminal tab.
const launchTimeout = 30 * time.Second

// openURL opens url in the default browser.
func openURL(url string) error {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("open", url)
	case "linux":
		cmd = exec.Command("xdg-open", url)
	default:
		return fmt.Errorf("opening URLs not supported on %s", runtime.GOOS)
	}
	return cmd.Start()
}

// launchReview shells out to `zen review <number> --repo <repo>`, reusing
// the exact worktree-creation and terminal-tab-opening flow a user gets by
// running that command directly. The board keeps running; the new agent
// session opens in its own tab. With review_command set, choices become
// --choice flags and the launch may take as long as the command may.
func launchReview(cfg *config.Config, repoShort string, prNumber int, choices map[string]string) error {
	bin, err := os.Executable()
	if err != nil {
		bin = "zen"
	}
	timeout := launchTimeout
	if cfg.ReviewCommand != "" {
		timeout = review.CommandTimeout
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, reviewArgs(cfg, repoShort, prNumber, choices)...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		if ctx.Err() == context.DeadlineExceeded {
			return fmt.Errorf("zen review timed out after %s", timeout)
		}
		msg := string(out)
		if msg == "" {
			msg = err.Error()
		}
		return fmt.Errorf("zen review failed: %s", msg)
	}
	return nil
}

// reviewArgs is the zen argv launchReview runs. Choices are passed in
// review_choices order so the command line is stable.
func reviewArgs(cfg *config.Config, repoShort string, prNumber int, choices map[string]string) []string {
	args := []string{"review", strconv.Itoa(prNumber), "--repo", repoShort}
	for _, name := range cfg.ReviewChoices.Names() {
		if v, ok := choices[name]; ok {
			args = append(args, "--choice", name+"="+v)
		}
	}
	return args
}
