#!/usr/bin/env bash
# macOS test for valise: runs a prebuilt valise binary on this Mac, with
# Homebrew, and checks exit codes and key output lines of each scenario.
#
# Usage: CI=true test/e2e/macos.sh <valise-binary>
#
# There is no container: it REMOVES and installs the Homebrew formula tree
# on the machine it runs on, so it refuses to run unless CI=true. The rc
# file and the folder it writes go to a temporary home directory. Services
# are not tested. Written for the bash 3.2 of macOS.
#
# Prints PASS or FAIL per scenario and exits 1 when any scenario fails,
# 2 on a usage or setup error.
set -euo pipefail

die() {
	printf 'macos: %s\n' "$*" >&2
	exit 2
}

[[ $# -eq 1 ]] || die "usage: CI=true $0 <valise-binary>"
[[ $(uname -s) == Darwin ]] || die "this test needs macOS"
[[ ${CI:-} == true ]] || die "it changes the Homebrew packages of this machine: set CI=true to run it"
[[ -f $1 && -x $1 ]] || die "not an executable file: $1"
command -v brew >/dev/null || die "brew not found"
valise=$(cd -- "$(dirname -- "$1")" && pwd)/$(basename -- "$1")

export HOMEBREW_NO_AUTO_UPDATE=1 HOMEBREW_NO_INSTALL_CLEANUP=1

# Inside the real home directory: valise refuses system directories, and
# the default temporary directory of macOS is under /private/var.
home=$(mktemp -d "$HOME/valise-e2e.XXXXXX")
trap 'rm -rf -- "$home"' EXIT
output=$home/output
manifest=$home/valise.toml
cat >"$manifest" <<'TOML'
[valise]
schema = 1

[tools]
tree = "latest"

[folders]
code = "~/code"

[env_vars]
EDITOR = "nano"
TOML

if brew list --formula tree >/dev/null 2>&1; then
	brew uninstall --formula tree >/dev/null || die "cannot remove tree"
fi

# Keep the real Homebrew cache, filled here: brew looks for it in $HOME, and
# with an empty one it downloads its index and prints the progress to
# stderr, which valise check does not recognise yet and reports as an error.
brew info --formula tree >/dev/null || die "cannot read the Homebrew index"
HOMEBREW_CACHE=$(brew --cache)
export HOMEBREW_CACHE

passed=0
failed=0
code=0
problems=()

# run runs valise in the temporary home directory with stdin from /dev/null,
# and keeps its exit code and combined output.
run() {
	code=0
	(cd -- "$home" && HOME=$home SHELL=/bin/zsh "$valise" "$@") </dev/null >"$output" 2>&1 || code=$?
}

expect_code() {
	[[ $code -eq $1 ]] || problems+=("exit code $code, want $1")
}

expect_line() {
	grep -qF -- "$1" "$output" || problems+=("no line with: $1")
}

finish() {
	if [[ ${#problems[@]} -eq 0 ]]; then
		printf 'PASS  %s\n' "$1"
		passed=$((passed + 1))
	else
		printf 'FAIL  %s\n' "$1"
		printf '      %s\n' "${problems[@]}"
		printf '      --- output ---\n'
		sed 's/^/      | /' "$output"
		failed=$((failed + 1))
	fi
	problems=()
}

run check -f "$manifest"
expect_code 4
expect_line "missing (formula tree)"
finish "check: tree is missing before unpack"

run plan -f "$manifest"
expect_code 0
expect_line "brew install tree"
finish "plan: lists the formula"

run unpack --yes -f "$manifest"
expect_code 0
brew list --formula tree >/dev/null 2>&1 || problems+=("tree is not installed")
[[ -d $home/code ]] || problems+=("the folder ~/code was not created")
grep -qxF "export EDITOR='nano'" "$home/.zshrc" 2>/dev/null || problems+=("EDITOR is not in ~/.zshrc")
finish "unpack: installs the formula, the folder and the variable"

run check -f "$manifest"
expect_code 0
expect_line "This machine matches the file."
finish "check: the machine matches after unpack"

# Without --yes and without a terminal, a plan with changes is refused.
run unpack -f "$manifest"
expect_code 0
expect_line "Nothing was changed."
finish "unpack: a second run changes nothing"

run pack --yes -f "$home/packed.toml"
expect_code 0
grep -q '^tree = ' "$home/packed.toml" 2>/dev/null || problems+=("tree is not in the packed file")
finish "pack: captures the formula"

printf '==> macOS: %d passed, %d failed\n' "$passed" "$failed"
[[ $failed -eq 0 ]]
