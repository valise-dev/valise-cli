#!/usr/bin/env bash
# Checks that every commit of a range, merges aside, is signed off by its
# author or committer (Developer Certificate of Origin, see CONTRIBUTING.md).
#
# Usage: .github/scripts/check-dco.sh <base-commit> <head-commit>
#
# Prints the commits without a valid sign-off and exits 1 when there is any,
# 2 on a usage error.
set -euo pipefail

[[ $# -eq 2 ]] || {
	printf 'usage: %s <base-commit> <head-commit>\n' "$0" >&2
	exit 2
}
base=$(git rev-parse --verify --quiet --end-of-options "$1^{commit}") || { printf 'unknown commit: %s\n' "$1" >&2; exit 2; }
head=$(git rev-parse --verify --quiet --end-of-options "$2^{commit}") || { printf 'unknown commit: %s\n' "$2" >&2; exit 2; }

# Dependabot signs off with another address than the one it commits with.
readonly DEPENDABOT_AUTHOR='49699333+dependabot[bot]@users.noreply.github.com'
readonly DEPENDABOT_SIGNER='support@github.com'

commits=$(git rev-list --no-merges "$base..$head")
total=0
missing=0
while IFS= read -r commit; do
	[[ -n $commit ]] || continue
	total=$((total + 1))
	author=$(git show -s --format=%ae "$commit")
	committer=$(git show -s --format=%ce "$commit")
	signers=$(git show -s --format='%(trailers:key=Signed-off-by,valueonly)' "$commit")
	accepted=("$author" "$committer")
	[[ $author != "$DEPENDABOT_AUTHOR" ]] || accepted+=("$DEPENDABOT_SIGNER")
	signed=false
	for email in "${accepted[@]}"; do
		if [[ -n $email ]] && grep -qiF -- "<$email>" <<<"$signers"; then
			signed=true
		fi
	done
	if [[ $signed == false ]]; then
		missing=$((missing + 1))
		printf 'not signed off by its author: %s\n' "${commit:0:12}"
	fi
done <<<"$commits"

if [[ $missing -gt 0 ]]; then
	printf '%d of %d commits need "Signed-off-by: Name <email>" with the email of the commit.\n' "$missing" "$total"
	printf 'Fix the last one with: git commit --amend -s --no-edit\n'
	printf 'Fix all of them with:  git rebase --signoff main\n'
	exit 1
fi
printf 'All %d commits are signed off.\n' "$total"
