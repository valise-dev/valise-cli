#!/usr/bin/env bash
# Container tests for valise: runs a prebuilt static valise binary inside a
# fresh container of a stock Debian or Ubuntu image, as an unprivileged user
# whose only sudo rule is NOPASSWD (the user has no password), and checks
# exit codes and key output lines of each scenario.
#
# Usage: test/e2e/run.sh [--suite distro|repos] <image> <valise-binary>
#
#   distro  distribution packages only (default; needs the distribution
#           mirrors, nothing else)
#   repos   third-party apt repositories (NodeSource, GitHub CLI); needs
#           network access to them
#
# Prints PASS or FAIL per scenario and exits 1 when any scenario fails,
# 2 on a usage or setup error. Needs Docker. The container is removed on exit.
set -euo pipefail

readonly E2E_USER=tester
readonly MANIFESTS=/e2e/manifests

usage() {
	printf 'usage: %s [--suite distro|repos] <image> <valise-binary>\n' "$0" >&2
	exit 2
}

die() {
	printf 'e2e: %s\n' "$*" >&2
	exit 2
}

suite=distro
if [[ ${1:-} == --suite ]]; then
	[[ $# -ge 2 ]] || usage
	suite=$2
	shift 2
fi
[[ $# -eq 2 ]] || usage
[[ $suite == distro || $suite == repos ]] || usage
image=$1
binary=$2

[[ -n $image && $image != -* ]] || die "invalid image name: $image"
[[ -f $binary && -x $binary ]] || die "not an executable file: $binary"
command -v docker >/dev/null || die "docker not found"

binary=$(cd -- "$(dirname -- "$binary")" && pwd)/$(basename -- "$binary")
manifests_dir=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)/manifests

container=valise-e2e-$$-$RANDOM
output=$(mktemp)
cleanup() {
	docker rm --force "$container" >/dev/null 2>&1 || true
	rm -f -- "$output"
}
trap cleanup EXIT

printf '==> %s: starting container %s (suite %s)\n' "$image" "$container" "$suite"
docker run --detach --name "$container" \
	--mount "type=bind,source=$binary,target=/usr/local/bin/valise,readonly" \
	--mount "type=bind,source=$manifests_dir,target=$MANIFESTS,readonly" \
	-- "$image" sleep infinity >/dev/null || die "cannot start $image"

# sudo and the CA certificates are the only extra packages. The apt lists are
# kept on purpose: valise plan checks packages against them. The user is
# created without a password; sudo lets it run anything without one.
printf '==> preparing the container\n'
docker exec --interactive --env DEBIAN_FRONTEND=noninteractive \
	"$container" sh -eu -s -- "$E2E_USER" >"$output" 2>&1 <<'SETUP' || {
apt-get update -qq -o Acquire::Retries=3
apt-get install -qq -y --no-install-recommends sudo ca-certificates >/dev/null
useradd --create-home --shell /bin/bash "$1"
printf '%s ALL=(ALL) NOPASSWD: ALL\n' "$1" >/etc/sudoers.d/valise-e2e
chmod 0440 /etc/sudoers.d/valise-e2e
visudo -cq
SETUP
	cat -- "$output" >&2
	die "cannot prepare the container"
}

passed=0
failed=0
scenario=
problems=()
code=0

# start names the scenario that the next run and expect calls belong to.
start() {
	scenario=$1
	problems=()
}

# run_as runs valise as the given user in the container, with stdin from
# /dev/null, and keeps its exit code and combined output.
run_as() {
	local user=$1
	shift
	code=0
	docker exec --interactive --user "$user" --workdir "/home/$E2E_USER" \
		"$container" valise "$@" </dev/null >"$output" 2>&1 || code=$?
}

expect_code() {
	[[ $code -eq $1 ]] || problems+=("exit code $code, want $1")
}

# expect_line checks that a line of the output contains the fixed text.
expect_line() {
	grep -qF -- "$1" "$output" || problems+=("no line with: $1")
}

finish() {
	if [[ ${#problems[@]} -eq 0 ]]; then
		printf 'PASS  %s\n' "$scenario"
		passed=$((passed + 1))
		return
	fi
	printf 'FAIL  %s\n' "$scenario"
	printf '      %s\n' "${problems[@]}"
	printf '      --- output ---\n'
	sed 's/^/      | /' "$output"
	failed=$((failed + 1))
}

distro_suite() {
	local happy=$MANIFESTS/happy.toml

	start "check: invalid file exits 2"
	run_as "$E2E_USER" check -f "$MANIFESTS/invalid.toml"
	expect_code 2
	expect_line 'unknown tool "nosuchtool"'
	finish

	start "unpack: refused as root"
	run_as root unpack --yes -f "$happy"
	expect_code 1
	expect_line "unpack must not run as root; nothing was changed"
	finish

	start "plan: plan error exits 3"
	run_as "$E2E_USER" plan -f "$MANIFESTS/plan-error.toml"
	expect_code 3
	expect_line "vscode has no package in the distribution repositories"
	finish

	start "unpack: plan error exits 3 before changing anything"
	run_as "$E2E_USER" unpack --yes -f "$MANIFESTS/plan-error.toml"
	expect_code 3
	expect_line "Nothing was changed. Fix the errors of this plan before applying it."
	finish

	start "check: machine differs before unpack (exit 4)"
	run_as "$E2E_USER" check -f "$happy"
	expect_code 4
	expect_line "jq     missing (package jq)"
	expect_line "This machine differs from the file"
	finish

	start "plan: lists the packages"
	run_as "$E2E_USER" plan -f "$happy"
	expect_code 0
	expect_line "--no-install-recommends htop jq redis-server tmux"
	expect_line "jq --version"
	finish

	start "unpack: installs the packages and runs the hook"
	run_as "$E2E_USER" unpack --yes --allow-hooks -f "$happy"
	expect_code 0
	expect_line "Plan applied."
	expect_line "jq-1."
	expect_line "Hooks done."
	finish

	start "check: machine matches after unpack"
	run_as "$E2E_USER" check -f "$happy"
	expect_code 0
	expect_line "This machine matches the file."
	finish

	start "unpack: hooks-only file runs its hook as the user"
	run_as "$E2E_USER" unpack --allow-hooks -f "$MANIFESTS/hooks-only.toml"
	expect_code 0
	expect_line "hook ran as $E2E_USER"
	finish
}

repos_suite() {
	local repos=$MANIFESTS/repos.toml

	start "unpack: adds NodeSource and GitHub CLI and installs node, gh, git"
	run_as "$E2E_USER" unpack --yes -f "$repos"
	expect_code 0
	# Both repositories are added: gh must not fall back to the distribution.
	expect_line "Repositories to add (sudo):"
	expect_line "  nodesource: "
	expect_line "  github-cli: "
	expect_line "Plan applied."
	finish

	start "check: machine matches after unpack with repositories"
	run_as "$E2E_USER" check -f "$repos"
	expect_code 0
	expect_line "This machine matches the file."
	finish
}

"${suite}_suite"

printf '==> %s (%s): %d passed, %d failed\n' "$image" "$suite" "$passed" "$failed"
[[ $failed -eq 0 ]]
