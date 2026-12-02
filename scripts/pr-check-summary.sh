#!/usr/bin/env bash
# Posts (or updates) a single "CI summary" comment on the PR for $SHA once all
# of its check runs have completed. Runs on every completed check_run; exits
# early while sibling checks are still in flight. Fork PRs are skipped: the
# token cannot comment there.
set -u

MARKER='<!-- pr-check-summary -->'

PR_JSON=${PR_JSON:-'[]'}
PR=$(printf '%s' "$PR_JSON" | jq -r '.[0].number // empty' 2>/dev/null || true)
[ -n "$PR" ] || exit 0

# Same-repo heads only.
head_repo=$(gh pr view "$PR" --json headRepositoryOwner --jq '.headRepositoryOwner.login // empty' 2>/dev/null || true)
repo_owner=${GH_REPO%%/*}
[ "$head_repo" = "$repo_owner" ] || exit 0

runs=$(gh api "repos/$GH_REPO/commits/$SHA/check-runs?per_page=100" --jq '.check_runs')
pending=$(printf '%s' "$runs" | jq '[.[] | select(.status != "completed")] | length')
[ "$pending" = "0" ] || exit 0

total=$(printf '%s' "$runs" | jq 'length')
[ "$total" -gt 0 ] || exit 0

passed=$(printf '%s' "$runs" | jq '[.[] | select(.conclusion == "success" or .conclusion == "skipped" or .conclusion == "neutral")] | length')
failed=$(printf '%s' "$runs" | jq '[.[] | select(.conclusion == "failure" or .conclusion == "timed_out" or .conclusion == "cancelled" or .conclusion == "action_required")] | length')

{
  echo "$MARKER"
  echo "## CI summary — ${passed} passed, ${failed} failed (of ${total})"
  echo
  echo '| Check | Result |'
  echo '| --- | --- |'
  printf '%s' "$runs" | jq -r '.[] | "| \(.name) | \(if .conclusion == "success" or .conclusion == "skipped" or .conclusion == "neutral" then "pass" elif .conclusion == "failure" or .conclusion == "timed_out" or .conclusion == "cancelled" or .conclusion == "action_required" then "**fail**" else .conclusion end) ([logs](\(.html_url))) |"'
} > /tmp/pr-check-summary.md

comment_id=$(gh api "repos/$GH_REPO/issues/$PR/comments?per_page=100" --paginate \
  --jq ".[] | select(.body | contains(\"$MARKER\")) | .id" | head -1)

if [ -n "$comment_id" ]; then
  gh api -X PATCH "repos/$GH_REPO/issues/comments/$comment_id" -F body=@/tmp/pr-check-summary.md >/dev/null
else
  gh api -X POST "repos/$GH_REPO/issues/$PR/comments" -F body=@/tmp/pr-check-summary.md >/dev/null
fi
echo "Updated CI summary on PR #$PR (${passed} passed, ${failed} failed)"
