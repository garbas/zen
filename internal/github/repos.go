package github

import "github.com/mgreau/zen/internal/config"

// RepoFullName maps short repo name to full GitHub path using config.
func RepoFullName(cfg *config.Config, short string) string {
	return cfg.RepoFullName(short)
}

// RepoShortName maps full GitHub path to short repo name using config.
func RepoShortName(cfg *config.Config, full string) string {
	return cfg.RepoShortName(full)
}

// ReviewFilterFor is the review-request filter cfg asks for, with drafts
// dropped when ignoreDrafts is true (callers pass a flag override or
// cfg.IgnoreDrafts).
func ReviewFilterFor(cfg *config.Config, ignoreDrafts bool) ReviewFilter {
	return ReviewFilter{IgnoreDrafts: ignoreDrafts, OnlyUserRequests: !cfg.IncludeTeamRequests()}
}
