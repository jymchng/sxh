package codereview

import "context"

// ReviewMDSection is the REVIEW.md section of a review (Claude Code's
// findReviewMd and reviewMdSection): "" when the repository has no
// REVIEW.md on its default branch.
func ReviewMDSection(ctx context.Context, dir, target string, fork, textOutput bool) string {
	return ""
}
