#!/usr/bin/env bash
# Container tests for valise: runs a prebuilt static valise binary inside a
# fresh container of a stock Debian, Ubuntu, Fedora or Arch Linux image, as
# an unprivileged user whose only sudo rule is NOPASSWD (the user has no
# password), and checks exit codes and key output lines of each scenario.
#
# Usage: test/e2e/run.sh [--suite distro|repos] <image> <valise-binary>
#
#   distro  distribution packages only (default; needs the distribution
#           mirrors, nothing else); any of the images above
#   repos   third-party apt repositories (NodeSource, GitHub CLI, mise) and
#           mise use; needs network access to them; Debian and Ubuntu only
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

# The package manager of the image decides how the container is prepared
# and which install line and messages the scenarios expect.
family=$(docker exec "$container" sh -c 'for m in apt-get dnf pacman; do
	if command -v "$m" >/dev/null; then echo "${m%-get}"; exit; fi
done') || die "cannot inspect $image"
case $family in
apt | dnf | pacman) ;;
*) die "$image has neither apt-get, dnf nor pacman" ;;
esac
[[ $suite == distro || $family == apt ]] || die "suite $suite needs a Debian or Ubuntu image"

# sudo (and the CA certificates on apt) are the only extra packages. The
# package lists are kept on purpose: valise plan checks packages against
# them (apt lists, the dnf metadata cache, the pacman sync databases). On
# Arch the whole system is upgraded first: installing sudo after a bare
# database refresh would be a partial upgrade. The user is created without
# a password; sudo lets it run anything without one.
printf '==> preparing the container (%s)\n' "$family"
docker exec --interactive --env DEBIAN_FRONTEND=noninteractive \
	"$container" sh -eu -s -- "$E2E_USER" "$family" >"$output" 2>&1 <<'SETUP' || {
case $2 in
apt)
	apt-get update -qq -o Acquire::Retries=3
	apt-get install -qq -y --no-install-recommends sudo ca-certificates >/dev/null
	;;
dnf) dnf install -y -q --setopt=retries=3 sudo >/dev/null ;;
pacman) pacman -Syu --noconfirm --needed sudo >/dev/null ;;
esac
useradd --create-home --shell /bin/bash "$1"
printf '%s ALL=(ALL) NOPASSWD: ALL\n' "$1" >/etc/sudoers.d/valise-e2e
chmod 0440 /etc/sudoers.d/valise-e2e
visudo -cq
SETUP
	cat -- "$output" >&2
	die "cannot prepare the container"
}

# What the distro suite expects from each package manager: the options that
# end the install command, before the packages, the end of the install line
# of happy.toml (redis is valkey on Fedora and Arch) and the error of
# plan-error.toml.
case $family in
apt)
	install_options="--no-install-recommends"
	happy_install="$install_options htop jq redis-server tmux"
	plan_error="vscode has no package in the distribution repositories"
	;;
dnf)
	install_options="--setopt=install_weak_deps=False --"
	happy_install="$install_options htop jq tmux valkey"
	plan_error="vscode is not available with dnf on this platform"
	;;
pacman)
	install_options="--needed --noconfirm --"
	happy_install="$install_options htop jq tmux valkey"
	plan_error="vscode is not available with pacman on this platform"
	;;
esac

passed=0
failed=0
scenario=
problems=()
code=0
# run_env holds extra docker exec options, such as --env, for run_as.
run_env=()
# run_dir is the working directory of run_as; empty means the home
# directory of $E2E_USER.
run_dir=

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
	docker exec --interactive "${run_env[@]}" --user "$user" --workdir "${run_dir:-/home/$E2E_USER}" \
		"$container" valise "$@" </dev/null >"$output" 2>&1 || code=$?
}

expect_code() {
	[[ $code -eq $1 ]] || problems+=("exit code $code, want $1")
}

# expect_line checks that a line of the output contains the fixed text.
expect_line() {
	grep -qF -- "$1" "$output" || problems+=("no line with: $1")
}

# expect_exact checks that a line of the output is exactly the text.
expect_exact() {
	grep -qxF -- "$1" "$output" || problems+=("no line that is: $1")
}

# expect_absent checks that no line of the output contains the fixed text
# $1; $2 names it in the failure, so that a secret is never printed.
expect_absent() {
	! grep -qF -- "$1" "$output" || problems+=("output holds $2")
}

# expect_nothing_done checks that unpack left out everything, ran nothing
# and asked nothing: without --yes and without a terminal, a plan with
# changes is refused.
expect_nothing_done() {
	expect_code 0
	expect_exact "Nothing to change."
	expect_exact "Already installed, left as they are:"
	expect_exact "Nothing was changed."
	expect_absent "sudo" "a step run as root"
	expect_absent "==> " "a step"
	expect_absent "Repositories to add" "a repository to add"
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

# identity_suite packs the shell, git identity and dotfiles repository of
# the test user: a global git configuration with an include, and a
# dotfiles clone whose origin URL holds a (fake) token.
identity_suite() {
	local home=/home/$E2E_USER
	# A fake GitHub token, built so that secret scanners do not flag it.
	local token
	token="ghp_$(printf 'a1B2%.0s' {1..9})"

	start "pack: captures shell, git and dotfiles without credentials"
	docker exec --user "$E2E_USER" --env HOME="$home" "$container" sh -c '
		mkdir -p "$HOME/.dotfiles/.git" &&
		printf "[include]\n\tpath = ~/.gitconfig.local\n[user]\n\tname = E2E User\n\temail = e2e@example.com\n[init]\n\tdefaultBranch = trunk\n" >"$HOME/.gitconfig" &&
		printf "[remote \"origin\"]\n\turl = https://e2e:%s@example.com/e2e/dotfiles.git\n" "$1" >"$HOME/.dotfiles/.git/config"
	' sh "$token" || problems+=("cannot write the git configuration")
	run_env=(--env HOME="$home" --env SHELL=/bin/bash)
	run_as "$E2E_USER" pack --yes --dotfiles -f /tmp/identity.toml
	expect_code 0
	expect_line "~/.gitconfig: include.path not followed"
	expect_line "credentials removed from the source URL"
	expect_absent "$token" "the token"
	docker exec "$container" cat /tmp/identity.toml >"$output" 2>&1 ||
		problems+=("cannot read /tmp/identity.toml")
	expect_line '[shell]'
	expect_line 'default = "bash"'
	expect_line 'name = "E2E User"'
	expect_line 'email = "e2e@example.com"'
	expect_line 'default_branch = "trunk"'
	expect_line 'source = "https://example.com/e2e/dotfiles.git"'
	expect_absent "$token" "the token"
	expect_absent "e2e:" "the user of the URL"
	finish

	start "check: the file with shell, git and dotfiles loads"
	run_as "$E2E_USER" check -f /tmp/identity.toml
	expect_code 0
	finish

	start "pack --redact: leaves out the name, email and dotfiles"
	run_as "$E2E_USER" pack --redact --yes --dotfiles -f /tmp/redacted.toml
	expect_code 0
	docker exec "$container" cat /tmp/redacted.toml >"$output" 2>&1 ||
		problems+=("cannot read /tmp/redacted.toml")
	expect_line "# Redacted: git name, email, dotfiles source and env values with the user name or internal hosts left out."
	expect_line 'default = "bash"'
	expect_line 'default_branch = "trunk"'
	expect_absent "E2E User" "the git name"
	expect_absent "e2e@example.com" "the git email"
	expect_absent "[dotfiles]" "[dotfiles]"
	finish

	start "check: the redacted file loads"
	run_as "$E2E_USER" check -f /tmp/redacted.toml
	expect_code 0
	finish
	run_env=()
}

# env_suite packs [env_vars] and [folders]: EDITOR and GOPATH from the
# environment, a valise block in ~/.bashrc with a quoted value, a (fake)
# token and a value holding the user name, and the folders ~/code and
# ~/projects.
env_suite() {
	local home=/home/$E2E_USER
	local token
	token="ghp_$(printf 'c3D4%.0s' {1..9})"

	start "pack: captures env vars and folders, a token as a secret marker"
	local block
	block=$(printf '%s\n' '# >>> valise >>>' "export MSG='it'\\''s ok'" "export DEPLOY_TOKEN='$token'" \
		"export DATA='/srv/$E2E_USER/data'" '# <<< valise <<<')
	docker exec --user "$E2E_USER" --env HOME="$home" "$container" sh -c '
		mkdir -p "$HOME/code" "$HOME/projects" && printf "%s\n" "$1" >>"$HOME/.bashrc"
	' sh "$block" || problems+=("cannot write ~/.bashrc")
	run_env=(--env HOME="$home" --env SHELL=/bin/bash --env EDITOR=vim --env GOPATH="$home/go")
	run_as "$E2E_USER" pack --yes --folders -f /tmp/env.toml
	expect_code 0
	expect_line "DEPLOY_TOKEN: looks like a GitHub token; written as \${secret:DEPLOY_TOKEN}"
	expect_absent "$token" "the token"
	docker exec "$container" cat /tmp/env.toml >"$output" 2>&1 ||
		problems+=("cannot read /tmp/env.toml")
	expect_line '[env_vars]'
	expect_line 'EDITOR = "vim"'
	expect_line 'GOPATH = "{{ user.home }}/go"'
	expect_line "MSG = \"it's ok\""
	expect_line 'DEPLOY_TOKEN = "${secret:DEPLOY_TOKEN}"'
	expect_line '[folders]'
	expect_line 'code = "~/code"'
	expect_line 'projects = "~/projects"'
	expect_absent "$token" "the token"
	expect_absent "$home" "the home directory"
	finish

	start "check: the file with env vars and folders loads"
	run_as "$E2E_USER" check -f /tmp/env.toml
	expect_code 0
	finish

	start "pack --no-env --no-folders: neither section"
	run_as "$E2E_USER" pack --yes --no-env --no-folders -f /tmp/noenv.toml
	expect_code 0
	docker exec "$container" cat /tmp/noenv.toml >"$output" 2>&1 ||
		problems+=("cannot read /tmp/noenv.toml")
	expect_absent "[env_vars]" "[env_vars]"
	expect_absent "[folders]" "[folders]"
	finish

	start "pack --redact: leaves out env values with the user name"
	run_as "$E2E_USER" pack --redact --yes --folders -f /tmp/env-redacted.toml
	expect_code 0
	expect_line "env_vars.DATA: contains the user name"
	docker exec "$container" cat /tmp/env-redacted.toml >"$output" 2>&1 ||
		problems+=("cannot read /tmp/env-redacted.toml")
	expect_line 'GOPATH = "{{ user.home }}/go"'
	expect_line 'code = "~/code"'
	expect_absent "DATA" "the value with the user name"
	expect_absent "$token" "the token"
	finish

	start "check: the redacted file with env vars loads"
	run_as "$E2E_USER" check -f /tmp/env-redacted.toml
	expect_code 0
	finish
	run_env=()
}

# userconf_suite applies [folders] and [env_vars] as a fresh user, uconf,
# without sudo: plan, unpack --yes (bash), a re-run that writes nothing,
# a second file that replaces the block in place, fish, --allow-risky-env,
# a plan error that changes nothing and an rc file linked outside home.
userconf_suite() {
	local user=uconf
	local home=/home/$user
	local block_re='/^# >>> valise >>>$/,/^# <<< valise <<<$/'
	docker exec "$container" useradd --create-home --shell /bin/bash "$user" ||
		problems+=("cannot create $user")
	# The sentinels around the block must stay as they are.
	docker exec --user "$user" "$container" sh -c 'printf "# sentinel-before\n" >>"$HOME/.bashrc"' ||
		problems+=("cannot write ~/.bashrc")
	run_env=(--env HOME="$home" --env SHELL=/bin/bash)

	# in_home runs valise as the user, from the home directory.
	in_home() {
		code=0
		docker exec --interactive "${run_env[@]}" --user "$user" --workdir "$home" \
			"$container" valise "$@" </dev/null >"$output" 2>&1 || code=$?
	}
	# user_sh runs a shell script as the user, its output in $output.
	user_sh() {
		docker exec --user "$user" --env HOME="$home" "$container" bash -c "$1" >"$output" 2>&1 ||
			problems+=("script failed: $1")
	}

	start "plan: folders and env_vars"
	in_home plan --no-verify -f "$MANIFESTS/userconf.toml"
	expect_code 0
	expect_line "Folders (folders), created as your user, without sudo:"
	expect_line "  create   $home/code"
	expect_line "Environment variables (env_vars), in the valise block of ~/.bashrc, written as your user:"
	expect_line "export API_PIN='\${secret:API_PIN}'"
	expect_line "Risky variables (env_vars)"
	expect_line "export PATH='/opt/valise-e2e/bin:/usr/bin:/bin'"
	finish

	start "unpack --yes: folders created, block written, risky and secret skipped"
	in_home unpack --yes --no-verify -f "$MANIFESTS/userconf.toml"
	expect_code 0
	expect_line "==> mkdir -p $home/code"
	expect_line "==> write the valise block of ~/.bashrc"
	expect_line "1 risky variable not written (PATH)"
	expect_line "warning: env_vars.API_PIN: not written"
	expect_line "Plan applied."
	user_sh "test -d ~/code && test -d ~/work/$user && echo dirs-ok; sed -n '$block_re p' ~/.bashrc >/tmp/uconf-block.sh;
		bash -c '. /tmp/uconf-block.sh; printf \"%s|%s|%s\n\" \"\$EDITOR\" \"\$GOPATH\" \"\$MSG\"';
		grep -qx '# sentinel-before' ~/.bashrc && echo sentinel-kept; grep -q '^export PATH=' ~/.bashrc || echo no-path"
	expect_line "dirs-ok"
	expect_line "nano|$home/go|it's \$(echo not-run) \`x\` \\ ok"
	expect_line "sentinel-kept"
	expect_line "no-path"
	finish

	start "unpack again: nothing written, same file"
	user_sh "sha256sum ~/.bashrc >/tmp/uconf-sum"
	in_home unpack --yes --no-verify -f "$MANIFESTS/userconf.toml"
	expect_code 0
	expect_line "~/.bashrc: the valise block already holds these variables; not written"
	user_sh "sha256sum -c /tmp/uconf-sum"
	expect_line ": OK"
	finish

	start "unpack userconf2: the block is replaced in place"
	user_sh "printf '# sentinel-after\n' >>~/.bashrc; sed '$block_re d' ~/.bashrc | sha256sum >/tmp/uconf-outside"
	in_home unpack --yes --no-verify -f "$MANIFESTS/userconf2.toml"
	expect_code 0
	expect_line "No longer set, removed from the block: GOPATH"
	user_sh "[ \"\$(sed '$block_re d' ~/.bashrc | sha256sum)\" = \"\$(cat /tmp/uconf-outside)\" ] && echo outside-same; grep -c '^# >>> valise >>>$' ~/.bashrc;
		sed -n '$block_re p' ~/.bashrc"
	expect_line "outside-same"
	expect_line "export EDITOR='vim'"
	expect_absent "GOPATH" "GOPATH"
	finish

	start "unpack --allow-risky-env: PATH written"
	in_home unpack --yes --no-verify --allow-risky-env -f "$MANIFESTS/userconf.toml"
	expect_code 0
	user_sh "sed -n '$block_re p' ~/.bashrc"
	expect_line "export PATH='/opt/valise-e2e/bin:/usr/bin:/bin'"
	expect_line "export EDITOR='nano'"
	finish

	start "fish: config.fish created 0644, read back by pack"
	run_env=(--env HOME="$home" --env SHELL=/usr/bin/fish)
	in_home unpack --yes --no-verify -f "$MANIFESTS/userconf2.toml"
	expect_code 0
	expect_line "==> write the valise block of ~/.config/fish/config.fish"
	user_sh "stat -c %a ~/.config/fish/config.fish; cat ~/.config/fish/config.fish"
	expect_line "644"
	expect_line "set -gx EDITOR 'vim'"
	expect_line "set -gx MSG 'it\\'s \$(echo not-run) \`x\` \\\\ ok'"
	in_home pack --yes -f /tmp/uconf-fish.toml
	expect_code 0
	expect_line "~/.config/fish/config.fish: valise block read (EDITOR, MSG)"
	finish
	run_env=(--env HOME="$home" --env SHELL=/bin/bash)

	start "plan error: a folder that is a file changes nothing (exit 3)"
	user_sh "sha256sum ~/.bashrc >/tmp/uconf-sum"
	in_home unpack --yes --no-verify -f "$MANIFESTS/userconf-conflict.toml"
	expect_code 3
	expect_line "folders.rc: $home/.bashrc exists and is not a directory"
	user_sh "sha256sum -c /tmp/uconf-sum; test -e ~/not-created || echo not-created"
	expect_line ": OK"
	expect_line "not-created"
	finish

	start "rc linked outside home: refused, untouched (exit 3)"
	user_sh "cp ~/.bashrc /tmp/uconf-rc && rm ~/.bashrc && ln -s /tmp/uconf-rc ~/.bashrc && sha256sum /tmp/uconf-rc >/tmp/uconf-sum"
	in_home unpack --yes --no-verify -f "$MANIFESTS/userconf2.toml"
	expect_code 3
	expect_line "~/.bashrc is a symbolic link to /tmp/uconf-rc, outside your home directory; valise does not write there."
	user_sh "sha256sum -c /tmp/uconf-sum; test -L ~/.bashrc && echo still-link"
	expect_line ": OK"
	expect_line "still-link"
	finish
	run_env=()
}

# gitshell_suite applies [shell] and [git] as a fresh user, gshell, who
# may run sudo without a password: plan, unpack --yes (zsh installed, then
# usermod; the git configuration file edited in place), a re-run that
# changes nothing, a git file linked outside home (refused) and an
# XDG-only git file, edited in place.
gitshell_suite() {
	local user=gshell
	local home=/home/$user
	docker exec "$container" sh -eu -c '
		useradd --create-home --shell /bin/bash "$1"
		printf "%s ALL=(ALL) NOPASSWD: ALL\n" "$1" >/etc/sudoers.d/valise-e2e-gshell
		chmod 0440 /etc/sudoers.d/valise-e2e-gshell
		visudo -cq
	' sh "$user" || problems+=("cannot create $user")
	docker exec --user "$user" --env HOME="$home" "$container" \
		cp "$MANIFESTS/gitshell-initial.gitconfig" "$home/.gitconfig" || problems+=("cannot write ~/.gitconfig")
	run_env=(--env HOME="$home" --env SHELL=/bin/bash)

	in_home() {
		code=0
		docker exec --interactive "${run_env[@]}" --user "$user" --workdir "$home" \
			"$container" valise "$@" </dev/null >"$output" 2>&1 || code=$?
	}
	user_sh() {
		docker exec --user "$user" --env HOME="$home" "$container" bash -c "$1" >"$output" 2>&1 ||
			problems+=("script failed: $1")
	}

	start "plan: login shell after installing zsh, git values"
	in_home plan --no-verify -f "$MANIFESTS/gitshell.toml"
	expect_code 0
	expect_line "Login shell (shell.default), with sudo, after installing zsh:"
	expect_line "  /bin/bash -> /usr/bin/zsh (sudo usermod --shell /usr/bin/zsh -- $user)"
	expect_line "Environment variables (env_vars), in the valise block of ~/.zshrc, written as your user:"
	expect_line "Git (git), in ~/.gitconfig, written as your user, without sudo:"
	expect_line '  user.name: "Old" -> "Jane \"JD\" Doe #1; x"'
	expect_line '  init.defaultBranch: (not set) -> "trunk"'
	expect_line "warning: git: ~/.gitconfig has [include] or [includeIf] sections"
	finish

	start "unpack --yes: zsh installed, login shell changed, git file edited in place"
	in_home unpack --yes --no-verify -f "$MANIFESTS/gitshell.toml"
	expect_code 0
	expect_line "usermod --shell /usr/bin/zsh -- $user"
	expect_line "==> sudo -n usermod --shell "
	expect_line "==> write the valise block of ~/.zshrc"
	expect_line "==> write user.name, user.email, init.defaultBranch in ~/.gitconfig"
	expect_line "Plan applied."
	user_sh "getent passwd $user | cut -d: -f7; [ \"\$(sha256sum <~/.gitconfig)\" = \"\$(sha256sum <$MANIFESTS/gitshell-expected.gitconfig)\" ] && echo gitconfig-as-expected;
		git config --global --get user.name; git config --global --get init.defaultBranch; grep -x \"export EDITOR='vim'\" ~/.zshrc"
	expect_line "/zsh"
	expect_line "gitconfig-as-expected"
	expect_line 'Jane "JD" Doe #1; x'
	expect_line "trunk"
	expect_line "export EDITOR='vim'"
	finish

	# Same session: $SHELL still names bash; the rc file is the one of the
	# login shell in /etc/passwd, zsh.
	start "unpack again: nothing to change, same files"
	user_sh "sha256sum ~/.gitconfig ~/.zshrc >/tmp/gshell-sum"
	in_home unpack --yes --no-verify -f "$MANIFESTS/gitshell-again.toml"
	expect_code 0
	expect_line "Nothing to change."
	expect_line "  already zsh ("
	expect_line "~/.gitconfig already holds these values: nothing to write."
	expect_line "Nothing was changed."
	user_sh "sha256sum -c /tmp/gshell-sum"
	expect_line "/.gitconfig: OK"
	expect_line "/.zshrc: OK"
	finish

	start "git file linked outside home: refused, untouched (exit 3)"
	user_sh "mv ~/.gitconfig /tmp/gshell-gc && ln -s /tmp/gshell-gc ~/.gitconfig && sha256sum /tmp/gshell-gc >/tmp/gshell-sum"
	in_home unpack --yes --no-verify -f "$MANIFESTS/gitshell-again.toml"
	expect_code 3
	expect_line "git: ~/.gitconfig is a symbolic link to /tmp/gshell-gc, outside your home directory; valise does not write there."
	user_sh "sha256sum -c /tmp/gshell-sum; test -L ~/.gitconfig && echo still-link"
	expect_line ": OK"
	expect_line "still-link"
	finish

	start "XDG git file only: edited in place, no ~/.gitconfig created"
	user_sh "rm ~/.gitconfig && mkdir -p ~/.config/git && printf '[core]\n\teditor = vim\n' >~/.config/git/config"
	in_home unpack --yes --no-verify -f "$MANIFESTS/gitshell-again.toml"
	expect_code 0
	expect_line "==> write user.name, user.email, init.defaultBranch in ~/.config/git/config"
	user_sh "test -e ~/.gitconfig || echo no-dotfile; head -2 ~/.config/git/config; git config --global --get user.email"
	expect_line "no-dotfile"
	expect_line "editor = vim"
	expect_line "jane@example.com"
	finish
	run_env=()
}

# dotfiles_suite places [dotfiles] from a tree in the home directory as
# fresh users, without sudo: plan and unpack --yes in symlink mode (a
# ~/.bashrc of the user backed up, the env_vars block written into the
# dotfiles tree through the link), a re-run that writes nothing, then copy
# mode as another user, whose tree others can then write. The clone of an
# https:// source is not tested here: it needs a remote repository
# (file:// is refused by design).
dotfiles_suite() {
	local user home
	# as_user runs valise as $user, from its home directory.
	as_user() {
		code=0
		docker exec --interactive --env HOME="$home" --env SHELL=/bin/bash --user "$user" --workdir "$home" \
			"$container" valise "$@" </dev/null >"$output" 2>&1 || code=$?
	}
	# df_sh runs a shell script as $user, its output in $output.
	df_sh() {
		docker exec --user "$user" --env HOME="$home" "$container" bash -c "$1" >"$output" 2>&1 ||
			problems+=("script failed: $1")
	}
	# new_user creates $1 with the dotfiles tree in ~/dots, a .gitignore
	# there that is not placed, and a ~/.bashrc of its own.
	new_user() {
		user=$1
		home=/home/$user
		docker exec "$container" useradd --create-home --shell /bin/bash "$user" ||
			problems+=("cannot create $user")
		df_sh "cp -R $MANIFESTS/dotfiles ~/dots && printf 'x\n' >~/dots/.gitignore && printf '# mine\n' >~/.bashrc"
	}

	new_user dfsym
	start "plan: dotfiles linked, ~/.bashrc replaced, env_vars into the tree"
	as_user plan --no-verify -f "$MANIFESTS/dotfiles-symlink.toml"
	expect_code 0
	expect_line "Dotfiles (dotfiles), from ~/dots, symlink mode, placed as your user, without sudo:"
	expect_line "  link  ~/.config/valise-e2e/settings -> ~/dots/.config/valise-e2e/settings"
	expect_line "  link  ~/.bashrc -> ~/dots/.bashrc (replaces the file there)"
	expect_line "  The files replaced are moved first to ~/.local/state/valise/backup/<timestamp>/ (mode 0700)"
	expect_line "  Note: env_vars writes into the dotfiles repository: ~/.bashrc is ~/dots/.bashrc."
	expect_absent ".gitignore" "the .gitignore of the tree"
	expect_absent "README.md" "the README.md of the tree"
	finish

	start "unpack --yes: links written, ~/.bashrc backed up, block in the tree"
	as_user unpack --yes --no-verify -f "$MANIFESTS/dotfiles-symlink.toml"
	expect_code 0
	expect_line "==> back up ~/.bashrc to ~/.local/state/valise/backup/"
	expect_line "==> link ~/.bashrc -> ~/dots/.bashrc"
	expect_line "==> link ~/.config/valise-e2e/settings -> ~/dots/.config/valise-e2e/settings"
	expect_line "==> write the valise block of ~/.bashrc"
	expect_line "Plan applied."
	df_sh "readlink ~/.bashrc; readlink ~/.config/valise-e2e/settings; test -L ~/.config || echo config-is-dir;
		test -e ~/.gitignore || echo no-gitignore; grep -c \"^export EDITOR='nano'\$\" ~/dots/.bashrc;
		cat ~/.local/state/valise/backup/*/.bashrc; stat -c 'backup-%a' ~/.local/state/valise/backup/*/"
	expect_line "$home/dots/.bashrc"
	expect_line "$home/dots/.config/valise-e2e/settings"
	expect_line "config-is-dir"
	expect_line "no-gitignore"
	expect_line "# mine"
	expect_line "backup-700"
	finish

	start "unpack again: nothing written"
	df_sh "sha256sum ~/dots/.bashrc >/tmp/dfsym-sum"
	as_user unpack --yes --no-verify -f "$MANIFESTS/dotfiles-symlink.toml"
	expect_code 0
	expect_line "  2 files already in place."
	expect_line "Nothing was changed."
	df_sh "sha256sum -c /tmp/dfsym-sum; ls ~/.local/state/valise/backup | wc -l"
	expect_line ": OK"
	expect_line "1"
	finish

	new_user dfcopy
	start "unpack --yes in copy mode: copies, ~/.bashrc backed up"
	as_user unpack --yes --no-verify -f "$MANIFESTS/dotfiles-copy.toml"
	expect_code 0
	expect_line "  copy  ~/.bashrc from ~/dots/.bashrc (mode 0644) (replaces the file there)"
	expect_line "==> copy ~/dots/.bashrc to ~/.bashrc"
	expect_line "==> copy ~/dots/.config/valise-e2e/settings to ~/.config/valise-e2e/settings"
	df_sh "test -L ~/.bashrc || echo not-link; [ \"\$(sha256sum <~/.bashrc)\" = \"\$(sha256sum <~/dots/.bashrc)\" ] && echo same; stat -c 'mode-%a' ~/.bashrc"
	expect_line "not-link"
	expect_line "same"
	expect_line "mode-644"
	as_user unpack --yes --no-verify -f "$MANIFESTS/dotfiles-copy.toml"
	expect_code 0
	expect_line "Nothing was changed."
	finish

	start "plan: a file others can write skipped, a tree others can write refused"
	df_sh "chmod g+w ~/dots/.config/valise-e2e/settings"
	as_user plan --no-verify -f "$MANIFESTS/dotfiles-copy.toml"
	expect_code 0
	expect_line "warning: dotfiles: .config/valise-e2e/settings: writable by its group or by others (mode 0664); skipped"
	df_sh "chmod 0757 ~/dots"
	as_user plan --no-verify -f "$MANIFESTS/dotfiles-copy.toml"
	expect_code 3
	expect_line "error: dotfiles.source: the dotfiles source $home/dots is not safe: $home/dots is writable by its group or by others (mode 0757)"
	finish
}

# detect_suite packs, as a fresh user without mise, detect, the tools
# installed without mise from fake layouts the script writes (no network,
# nothing runs): node 22 from nvm, python 3.12 from pyenv, terraform and an
# asdf plugin not in the curated list from ~/.tool-versions, a loose
# ~/.cargo/bin/rg, ~/.local/bin/ruff linked into the uv tools, a loose
# /usr/local/bin/kubectl and go installed by hand in /usr/local/go (both
# removed at the end). Then check reports a [mise] tool found via nvm.
detect_suite() {
	local user=detect
	local home=/home/$user
	docker exec "$container" useradd --create-home --shell /bin/bash "$user" ||
		problems+=("cannot create $user")
	docker exec --user "$user" --env HOME="$home" "$container" sh -eu -c '
		mkdir -p "$HOME/.nvm/alias" "$HOME/.nvm/versions/node/v22.11.0/bin" \
			"$HOME/.pyenv/versions/3.12.4" "$HOME/.cargo/bin" \
			"$HOME/.local/bin" "$HOME/.local/share/uv/tools/ruff/bin"
		printf "22\n" >"$HOME/.nvm/alias/default"
		: >"$HOME/.nvm/versions/node/v22.11.0/bin/node"
		chmod 0755 "$HOME/.nvm/versions/node/v22.11.0/bin/node"
		printf "3.12.4\n" >"$HOME/.pyenv/version"
		printf "terraform 1.9.0\nmy-plugin 1.0.0\n" >"$HOME/.tool-versions"
		: >"$HOME/.cargo/bin/rg"
		chmod 0755 "$HOME/.cargo/bin/rg"
		: >"$HOME/.local/share/uv/tools/ruff/bin/ruff"
		chmod 0755 "$HOME/.local/share/uv/tools/ruff/bin/ruff"
		ln -s "$HOME/.local/share/uv/tools/ruff/bin/ruff" "$HOME/.local/bin/ruff"
		printf "[valise]\nschema = 1\n\n[mise.tools]\nnode = \"22\"\n" >"$HOME/mise-node.toml"
	' || problems+=("cannot write the layouts of the version managers")
	docker exec "$container" sh -eu -c 'mkdir -p /usr/local/go && printf "go1.27.5\ntime 2026-12-01\n" >/usr/local/go/VERSION' ||
		problems+=("cannot write /usr/local/go/VERSION")
	docker exec "$container" sh -eu -c ': >/usr/local/bin/kubectl && chmod 0755 /usr/local/bin/kubectl' ||
		problems+=("cannot write /usr/local/bin/kubectl")
	run_env=(--env HOME="$home" --env SHELL=/bin/bash)

	# as_detect runs valise as the user, from the home directory.
	as_detect() {
		code=0
		docker exec --interactive "${run_env[@]}" --user "$user" --workdir "$home" \
			"$container" valise "$@" </dev/null >"$output" 2>&1 || code=$?
	}

	start "pack --yes --stdout: tools installed without mise in [mise], not the unchecked ones"
	as_detect pack --yes --stdout
	expect_code 0
	expect_line "Found 7 tools installed without mise: 2 from asdf, 1 from nvm, 1 from pyenv, 1 installed by hand, 2 loose programs; proposed for [mise]."
	expect_line "[mise.tools]"
	expect_line 'node = "22"'
	expect_line 'python = "3.12"'
	expect_line 'terraform = "1"'
	expect_line 'go = "1.27"'
	expect_line 'mise = "latest"'
	expect_line "[ ] ripgrep"
	expect_line "[ ] kubectl"
	expect_line "[ ] my-plugin"
	expect_line "not in valise's list of mise registry names; check it is the same tool before including it"
	expect_line "ruff (uv, ~/.local/share/uv/tools): installed with uv tool; uv tools are not translated to [mise]"
	expect_absent 'ripgrep = "latest"' "ripgrep in [mise]"
	expect_absent 'kubectl = "latest"' "kubectl in [mise]"
	expect_absent 'my-plugin = ' "my-plugin in [mise]"
	expect_absent 'ruff = ' "ruff in [mise]"
	finish

	start "pack --include-loose: the unchecked entries too"
	as_detect pack --yes --stdout --include-loose
	expect_code 0
	expect_line 'ripgrep = "latest"'
	expect_line 'kubectl = "latest"'
	expect_line 'my-plugin = "1"'
	expect_line 'node = "22"'
	expect_absent 'ruff = ' "ruff in [mise]"
	finish

	start "pack --exclude node,terraform: a catalog id and a mise name left out of [mise]"
	as_detect pack --yes --stdout --exclude node,terraform
	expect_code 0
	expect_line "Excluded (--exclude): node, terraform"
	expect_line 'python = "3.12"'
	expect_absent 'node = "22"' "node in [mise]"
	expect_absent 'terraform = ' "terraform in [mise]"
	finish

	start "pack --no-detect: none of them"
	as_detect pack --yes --stdout --no-detect
	expect_code 0
	expect_absent "[mise.tools]" "[mise]"
	expect_absent 'node = "22"' "node"
	expect_absent 'python = "3.12"' "python"
	expect_absent 'terraform = ' "terraform"
	expect_absent 'go = "1.27"' "go"
	expect_absent 'ripgrep = ' "ripgrep"
	expect_absent 'kubectl = ' "kubectl"
	finish

	start "check: a [mise] tool missing in mise is found via nvm"
	as_detect check -f "$home/mise-node.toml"
	expect_code 4
	expect_line "  node  missing (requested 22; found via nvm at $home/.nvm/alias/default)"
	expect_line "This machine differs from the file: 1 mise tool."
	finish

	docker exec "$container" rm -rf /usr/local/go /usr/local/bin/kubectl ||
		printf 'e2e: cannot remove /usr/local/go and /usr/local/bin/kubectl\n' >&2
	run_env=()
}

# locale_suite generates the locale of [env_vars] LANG as a fresh user,
# loc, who may run sudo without a password: check warns before, plan
# shows the locale step (apt: the package locales and /etc/locale.gen;
# pacman: /etc/locale.gen; dnf: glibc-langpack-en), unpack --yes
# generates it without debconf noise, a new login shell sets it without
# the "Cannot set LC_CTYPE" warning, and a second unpack changes nothing.
# Then a locale the system lists without its codeset (vi_VN.UTF-8; en_AG.UTF-8
# on Arch, whose image has no definition of vi_VN) is generated too, the
# locales locale-gen would remove are kept or warned about (apt, pacman; see
# locale_kept_suite), and the ones the system does not support are only a
# warning.
locale_suite() {
	local user=loc
	local home=/home/$user
	local manifest=$MANIFESTS/locale.toml
	docker exec "$container" sh -eu -c '
		useradd --create-home --shell /bin/bash "$1"
		printf "%s ALL=(ALL) NOPASSWD: ALL\n" "$1" >/etc/sudoers.d/valise-e2e-loc
		chmod 0440 /etc/sudoers.d/valise-e2e-loc
		visudo -cq
	' sh "$user" || problems+=("cannot create $user")
	run_env=(--env HOME="$home" --env SHELL=/bin/bash)
	in_home() {
		code=0
		docker exec --interactive "${run_env[@]}" --user "$user" --workdir "$home" \
			"$container" valise "$@" </dev/null >"$output" 2>&1 || code=$?
	}
	user_sh() {
		docker exec --user "$user" --env HOME="$home" "$container" bash -c "$1" >"$output" 2>&1 ||
			problems+=("script failed: $1")
	}

	start "check: warns that the locale of LANG is missing"
	in_home check -f "$manifest"
	expect_code 0
	expect_line "warning: env_vars.LANG: the locale en_US.UTF-8 is not available on this machine"
	expect_absent "C.UTF-8 is not available" "a warning about C.UTF-8"
	finish

	start "plan: shows the locale step"
	in_home plan -f "$manifest"
	expect_code 0
	expect_line "Locales (sudo):"
	case $family in
	apt)
		expect_line "--no-install-recommends locales"
		expect_line "  en_US.UTF-8, for LANG: enabled in /etc/locale.gen after the package locales is installed, then generated with locale-gen"
		expect_line "  sudo mv -f -T -- /etc/locale.gen.valise-new /etc/locale.gen"
		expect_line "  sudo locale-gen"
		;;
	pacman)
		expect_line '  en_US.UTF-8, for LANG: enabled in /etc/locale.gen ("en_US.UTF-8 UTF-8"), then generated with locale-gen'
		expect_line "  sudo install -m 0644 -o 0 -g 0 /dev/stdin /etc/locale.gen.valise-new"
		expect_line "  sudo locale-gen"
		;;
	dnf)
		expect_line "--setopt=install_weak_deps=False -- glibc-langpack-en"
		expect_line "  en_US.UTF-8, for LANG: installed by glibc-langpack-en, with the packages"
		expect_absent "locale-gen" "a locale-gen step"
		;;
	esac
	expect_absent "C.UTF-8, for" "a step for C.UTF-8"
	finish

	start "unpack --yes: generates the locale"
	in_home unpack --yes -f "$manifest"
	expect_code 0
	expect_line "Plan applied."
	expect_absent "debconf: unable to initialize frontend" "debconf front end noise"
	case $family in
	apt)
		expect_line "==> sudo -n DEBIAN_FRONTEND=noninteractive apt-get install"
		expect_line "==> sudo -n locale-gen"
		;;
	pacman) expect_line "==> sudo -n locale-gen" ;;
	esac
	finish

	start "login shell: the locale is set, without a warning"
	user_sh "locale -a; bash -ilc locale 2>&1"
	expect_line "en_US.utf8"
	expect_line "LANG=en_US.UTF-8"
	expect_line "LC_COLLATE=C.UTF-8"
	expect_absent "Cannot set" "a locale warning"
	if [[ $family != dnf ]]; then
		docker exec "$container" sh -c 'stat -c "%a %u %g" /etc/locale.gen; grep -E "^en_US.UTF-8 UTF-8 *\$" /etc/locale.gen;
			ls /etc/locale.gen.valise-backup-* >/dev/null && echo backup-kept; test -e /etc/locale.gen.valise-new || echo no-temp' \
			>"$output" 2>&1 || problems+=("cannot read /etc/locale.gen")
		expect_line "644 0 0"
		expect_line "en_US.UTF-8 UTF-8"
		expect_line "backup-kept"
		expect_line "no-temp"
	fi
	finish

	start "unpack again: nothing to change; check has no warning"
	in_home unpack --yes -f "$manifest"
	expect_code 0
	expect_line "Nothing was changed."
	expect_absent "Locales (sudo)" "a locale step"
	in_home check -f "$manifest"
	expect_code 0
	expect_absent "is not available on this machine" "a locale warning"
	finish

	local locale=vi_VN.UTF-8
	manifest=$MANIFESTS/locale-codeset.toml
	if [[ $family == pacman ]]; then
		expect_unsupported "$manifest" "$locale"
		locale=en_AG.UTF-8
		manifest=$MANIFESTS/locale-codeset-arch.toml
	fi

	start "unpack --yes: generates $locale, listed without its codeset"
	in_home unpack --yes -f "$manifest"
	expect_code 0
	expect_line "  $locale, for LANG: "
	expect_line "Plan applied."
	expect_absent "warning: env_vars" "a locale warning"
	if [[ $family == dnf ]]; then
		expect_line "  $locale, for LANG: installed by glibc-langpack-vi, with the packages"
	else
		expect_line "enabled in /etc/locale.gen (\"${locale%.UTF-8} UTF-8\"), then generated with locale-gen"
		expect_exact "==> sudo -n locale-gen"
	fi
	finish

	start "$locale: programs get UTF-8, without a warning"
	user_sh "LC_ALL=$locale locale charmap; bash -ilc locale"
	expect_exact "UTF-8"
	expect_line "LANG=$locale"
	expect_absent "Cannot set" "a locale warning"
	expect_absent "cannot change locale" "a locale warning of bash"
	finish

	start "unpack again: nothing to change for $locale"
	in_home unpack --yes -f "$manifest"
	expect_code 0
	expect_line "Nothing was changed."
	expect_absent "Locales (sudo)" "a locale step"
	expect_absent "warning:" "a warning"
	finish

	[[ $family == dnf ]] || locale_kept_suite
	expect_unsupported "$MANIFESTS/locale-unsupported.toml" en_XX.UTF-8
	run_env=()
}

# locale_kept_suite checks that generating a locale does not break the
# others, on a machine with three made with localedef and not enabled in
# /etc/locale.gen, which locale-gen removes: en_GB, named by LC_TIME, is
# enabled and still works; en_CA is only a warning; en_IE is in a directory,
# which only the locale-gen of Ubuntu removes. The locales enabled before
# are in no warning. Only locale_suite calls it, for its in_home and
# user_sh.
locale_kept_suite() {
	local manifest=$MANIFESTS/locale-kept.toml
	local removed=en_CA.utf8 id
	id=$(docker exec "$container" sh -c '. /etc/os-release && echo "$ID"')
	[[ $id != ubuntu ]] || removed="en_CA.utf8, en_IE.utf8"

	start "unpack --yes: keeps the locale of LC_TIME that locale-gen would remove"
	docker exec "$container" sh -eu -c '
		localedef -i en_GB -f UTF-8 en_GB.UTF-8
		localedef -i en_CA -f UTF-8 en_CA.UTF-8
		localedef --no-archive -i en_IE -f UTF-8 /usr/lib/locale/en_IE.utf8
	' >"$output" 2>&1 || problems+=("cannot make the locales with localedef")
	in_home unpack --yes -f "$manifest"
	expect_code 0
	expect_exact '  en_NZ.UTF-8, for LANG: enabled in /etc/locale.gen ("en_NZ.UTF-8 UTF-8"), then generated with locale-gen'
	expect_exact '  en_GB.UTF-8, for LC_TIME: available, but locale-gen would remove it: enabled in /etc/locale.gen too ("en_GB.UTF-8 UTF-8")'
	expect_exact "warning: env_vars: locale-gen removes these locales of this machine unless /etc/locale.gen enables them: $removed"
	expect_absent "does not have it" "a warning about a locale that is missing"
	expect_line "Plan applied."
	finish

	start "both locales work; the one not named is gone"
	user_sh "locale -a; LC_ALL=en_GB.UTF-8 locale charmap; bash -ilc locale 2>&1"
	expect_exact "en_US.utf8"
	expect_exact "en_NZ.utf8"
	expect_exact "en_GB.utf8"
	expect_exact "UTF-8"
	expect_line "LC_TIME=en_GB.UTF-8"
	expect_absent "Cannot set" "a locale warning"
	expect_absent "en_CA" "en_CA, which locale-gen removes"
	if [[ $id == ubuntu ]]; then
		expect_absent "en_IE" "en_IE, whose directory locale-gen removes"
	else
		expect_exact "en_IE.utf8"
	fi
	finish

	start "unpack again: nothing to change, no locale warning"
	in_home unpack --yes -f "$manifest"
	expect_code 0
	expect_line "Nothing was changed."
	expect_absent "Locales (sudo)" "a locale step"
	expect_absent "warning:" "a warning"
	finish
}

# expect_unsupported checks that unpack only warns about the locale $2 of
# LANG in the manifest $1, which the system does not support, and runs
# nothing as root for it. Only locale_suite calls it, for its in_home.
expect_unsupported() {
	start "unpack --yes: $2 is not supported, only a warning"
	in_home unpack --yes -f "$1"
	expect_code 0
	expect_line "warning: env_vars.LANG: the locale $2 is not "
	expect_line "Plan applied."
	expect_absent "Locales (sudo)" "a locale step"
	expect_absent "==> sudo" "a step run as root"
	expect_absent "locale-gen" "a run of locale-gen"
	finish
}

# installed_suite checks that unpack leaves out what is installed already,
# after happy.toml was applied: nothing to do for packages.toml, only the
# missing package of partial.toml and, on apt, a package installed only as
# a dependency (apt-mark auto) installed once, which marks it as chosen, and
# then left out.
installed_suite() {
	start "unpack: every package installed, nothing changed or asked"
	run_as "$E2E_USER" unpack -f "$MANIFESTS/packages.toml"
	expect_nothing_done
	expect_line "  htop  "
	expect_line "  jq    "
	expect_line "  tmux  "
	finish

	start "unpack --yes: only the missing package is installed"
	run_as "$E2E_USER" unpack --yes -f "$MANIFESTS/partial.toml"
	expect_code 0
	expect_exact "Already installed, left as they are:"
	expect_line "  jq  "
	grep -qE -- "^==> sudo -n .*$install_options tree\$" "$output" ||
		problems+=("no install step for tree alone")
	expect_line "Plan applied."
	finish

	start "unpack again: the package installed last is left out too"
	run_as "$E2E_USER" unpack -f "$MANIFESTS/partial.toml"
	expect_nothing_done
	expect_line "  tree  "
	finish

	[[ $family == apt ]] || return 0
	start "unpack --yes: a package installed as a dependency is installed once"
	docker exec "$container" apt-mark auto jq >/dev/null || problems+=("cannot mark jq as a dependency")
	run_as "$E2E_USER" unpack --yes -f "$MANIFESTS/packages.toml"
	expect_code 0
	expect_line "(installed as a dependency; installing it marks it as chosen by you)"
	grep -qE -- "^==> sudo -n .*$install_options jq\$" "$output" ||
		problems+=("no install step for jq alone")
	expect_line "Plan applied."
	docker exec "$container" apt-mark showmanual jq >"$output" 2>&1 || problems+=("cannot read the mark of jq")
	expect_exact "jq"
	finish

	start "unpack again: the dependency is now left out"
	run_as "$E2E_USER" unpack -f "$MANIFESTS/packages.toml"
	expect_nothing_done
	expect_line "  jq    "
	finish
}

# init_suite creates a valise.toml with init, which asks nothing without a
# terminal, and checks that plan accepts it on this distribution: init must
# leave out the tools its package manager does not have. It installs
# nothing.
init_suite() {
	local file=/tmp/init-suite.toml

	start "init: without a terminal and without --env, refused (exit 1)"
	run_as "$E2E_USER" init -f "$file"
	expect_code 1
	expect_line "no environment package given; nothing was written"
	finish

	start "init --yes: writes the tools this distribution has"
	run_as "$E2E_USER" init --env=node,python,go --yes -f "$file"
	expect_code 0
	expect_line "Wrote $file."
	if [[ $family == dnf ]]; then
		expect_line "Left out, not available"
	else
		expect_absent "Left out, not available" "a tool left out"
	fi
	finish

	start "plan: accepts the file of init"
	run_as "$E2E_USER" plan -f "$file"
	expect_code 0
	expect_absent "unavailable" "an unavailable tool"
	finish

	start "init again: the file is not replaced without --force (exit 1)"
	run_as "$E2E_USER" init --env=node --yes -f "$file"
	expect_code 1
	expect_line "--force"
	finish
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
	expect_line "$plan_error"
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
	expect_line "$happy_install"
	expect_line "jq --version"
	finish

	mise_plan_suite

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

	start "pack: captures the tools installed by unpack"
	run_as "$E2E_USER" pack --yes -f /tmp/packed.toml
	expect_code 0
	expect_line "Wrote /tmp/packed.toml"
	expect_line "systemd is not running, so no service is captured."
	docker exec "$container" cat /tmp/packed.toml >"$output" 2>&1 ||
		problems+=("cannot read /tmp/packed.toml")
	expect_line "[valise]"
	expect_line "schema = 1"
	expect_line 'htop = "latest"'
	expect_line 'jq = "latest"'
	expect_line 'redis = "latest"'
	expect_line 'tmux = "latest"'
	finish

	start "pack: refuses to replace an existing file"
	run_as "$E2E_USER" pack --yes -f /tmp/packed.toml
	expect_code 1
	expect_line "/tmp/packed.toml already exists; nothing was written"
	finish

	start "check: the packed file matches this machine"
	run_as "$E2E_USER" check -f /tmp/packed.toml
	expect_code 0
	expect_line "This machine matches the file."
	finish

	installed_suite
	identity_suite
	env_suite
	userconf_suite
	gitshell_suite
	dotfiles_suite
	detect_suite
	init_suite
	locale_suite

	start "unpack: hooks-only file runs its hook as the user"
	run_as "$E2E_USER" unpack --allow-hooks -f "$MANIFESTS/hooks-only.toml"
	expect_code 0
	expect_line "hook ran as $E2E_USER"
	finish

	# Last: it removes the apt package lists, which the scenarios above need.
	if [[ $family == apt ]]; then
		start "plan: empty apt package lists exit 3 with a hint"
		docker exec "$container" sh -c 'rm -rf /var/lib/apt/lists/*' ||
			problems+=("cannot remove the apt package lists")
		run_as "$E2E_USER" plan -f "$MANIFESTS/not-installed.toml"
		expect_code 3
		expect_line "the apt package lists are empty; run 'sudo apt-get update' first"
		finish

		start "plan: packages installed already are not looked up in the lists"
		run_as "$E2E_USER" plan -f "$MANIFESTS/packages.toml"
		expect_code 0
		expect_exact "Nothing to change."
		expect_absent "package lists are empty" "the empty-lists error"
		finish

		# check exits 0 for the same machine and file.
		start "plan and unpack: a dependency that cannot be looked up is left as it is"
		docker exec "$container" apt-mark auto jq >/dev/null || problems+=("cannot mark jq as a dependency")
		run_as "$E2E_USER" plan -f "$MANIFESTS/packages.toml"
		expect_code 0
		expect_line "warning: tools.jq: cannot look up package jq: the apt package lists are empty; it is installed already ("
		expect_line "to mark it, run 'sudo apt-mark manual jq'"
		expect_exact "Nothing to change."
		expect_line "  jq    "
		run_as "$E2E_USER" unpack -f "$MANIFESTS/packages.toml"
		expect_code 0
		expect_exact "Nothing was changed."
		expect_absent "==> " "a step"
		run_as "$E2E_USER" check -f "$MANIFESTS/packages.toml"
		expect_code 0
		finish

		start "plan: no warning once the command of the warning marks the dependency"
		docker exec "$container" apt-mark manual jq >/dev/null || problems+=("cannot mark jq as manual")
		run_as "$E2E_USER" plan -f "$MANIFESTS/packages.toml"
		expect_code 0
		expect_exact "Nothing to change."
		expect_absent "warning:" "a warning"
		finish
	fi
}

# mise_plan_suite shows the plan of mise.toml: mise from [tools] and the
# mise use command, with the activation line in the valise block; on
# Fedora mise is not available (COPR only), a plan error.
mise_plan_suite() {
	local home=/home/$E2E_USER
	run_env=(--env HOME="$home" --env SHELL=/bin/bash)
	start "plan: [mise] tools, mise from [tools]"
	run_as "$E2E_USER" plan -f "$MANIFESTS/mise.toml"
	case $family in
	apt)
		expect_code 0
		expect_line "  mise: mise, for mise"
		expect_line "    URIs:        https://mise.jdx.dev/deb"
		expect_line "    Fingerprint: 24853EC9F655CE80B48E6C3A8B81C9D17413A06D"
		;;
	pacman)
		expect_code 0
		expect_line "--needed --noconfirm -- mise"
		;;
	dnf)
		expect_code 3
		expect_line "error: tools.mise: mise is not available with dnf"
		expect_line "sudo dnf copr enable jdxcode/mise && sudo dnf install mise"
		;;
	esac
	if [[ $family != dnf ]]; then
		expect_line "  /usr/bin/mise use --global jq@latest"
		expect_line "  mise: /usr/bin/mise, after installing mise with the packages above"
		expect_line "mise writes the tools to ~/.config/mise/config.toml"
		expect_line "eval \"\$('/usr/bin/mise' activate bash)\"  (activates mise, for [mise])"
	fi
	finish
	run_env=()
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

	# No repository added, no apt-get update, no question.
	start "unpack again: nothing to change with the repositories"
	run_as "$E2E_USER" unpack -f "$repos"
	expect_nothing_done
	expect_absent "apt-get" "a run of apt-get"
	expect_line "  gh    "
	expect_line "  git   "
	expect_line "  node  "
	finish

	local home=/home/$E2E_USER
	run_env=(--env HOME="$home" --env SHELL=/bin/bash)
	start "unpack: mise from its repository, then jq with mise use"
	run_as "$E2E_USER" unpack --yes --allow-mise-install -f "$MANIFESTS/mise.toml"
	expect_code 0
	expect_line "  mise: mise, for mise"
	expect_line "==> /usr/bin/mise use --global jq@latest"
	expect_line "==> write the valise block of ~/.bashrc"
	expect_line "Plan applied."
	finish

	start "unpack: the valise block activates mise"
	docker exec "$container" cat "$home/.bashrc" >"$output" 2>&1 ||
		problems+=("cannot read ~/.bashrc")
	expect_line "eval \"\$('/usr/bin/mise' activate bash)\""
	finish

	start "check: mise tools match after unpack"
	run_as "$E2E_USER" check -f "$MANIFESTS/mise.toml"
	expect_code 0
	expect_line "mise tools:"
	expect_line "  jq  ok ("
	expect_line "This machine matches the file."
	finish

	start "unpack again: no mise use, the activation line stays"
	docker exec --user "$E2E_USER" "$container" sh -c 'sha256sum "$1" >/tmp/mise-rc-sum' sh "$home/.bashrc" ||
		problems+=("cannot read ~/.bashrc")
	run_as "$E2E_USER" unpack -f "$MANIFESTS/mise.toml"
	expect_nothing_done
	expect_absent "apt-get" "a run of apt-get"
	expect_absent "mise use" "a run of mise use"
	expect_line "  mise  "
	grep -qE '^  jq    .* \(mise\)$' "$output" || problems+=("jq is not listed as installed by mise")
	docker exec --user "$E2E_USER" "$container" sh -c 'sha256sum -c /tmp/mise-rc-sum; cat "$1"' sh "$home/.bashrc" \
		>"$output" 2>&1 || problems+=("~/.bashrc changed")
	expect_line "eval \"\$('/usr/bin/mise' activate bash)\""
	finish

	# unpack runs mise in the home directory, with MISE_CEILING_PATHS: the
	# untrusted mise.toml of the directory valise is run from, whose [env]
	# mise would refuse, must not reach it.
	local project=$home/project
	start "control: mise refuses the untrusted mise.toml of a project"
	docker exec --user "$E2E_USER" "$container" sh -c \
		'mkdir -p "$1" && printf "%s\n" "[env]" "VALISE_E2E_UNTRUSTED = \"1\"" >"$1/mise.toml"' sh "$project" ||
		problems+=("cannot write $project/mise.toml")
	code=0
	docker exec "${run_env[@]}" --user "$E2E_USER" --workdir "$project" "$container" /usr/bin/mise env \
		</dev/null >"$output" 2>&1 || code=$?
	expect_line "not trusted"
	finish

	# mise-partial.toml adds yq to mise.toml, so that mise has one to install.
	start "unpack: only the missing mise tool, not affected by the mise.toml of the current directory"
	run_dir=$project
	run_as "$E2E_USER" unpack --yes --allow-mise-install -f "$MANIFESTS/mise-partial.toml"
	run_dir=
	expect_code 0
	expect_exact "==> /usr/bin/mise use --global yq@latest"
	expect_line "Plan applied."
	expect_absent "not trusted" "a mise trust error"
	expect_absent "mise trust" "a mise trust hint"
	finish
	run_env=()
}

"${suite}_suite"

printf '==> %s (%s): %d passed, %d failed\n' "$image" "$suite" "$passed" "$failed"
[[ $failed -eq 0 ]]
