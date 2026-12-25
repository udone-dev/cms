#!/bin/sh
# Installs udonecms: curl -fsSL https://cms.udone.dev/install.sh | sh
#
# It downloads the binary for this system from the GitHub release, checks it
# against the release's SHA256SUMS, and puts it in ~/.udone/bin,
# where udone is.
#
#   UDONE_CMS_VERSION   a version from 0.2.0 on (default: the latest release)
#   UDONE_INSTALL       where to install (default: ~/.udone)
set -eu

fail() {
	echo "udonecms install: $*" >&2
	exit 1
}

# Everything runs from main, called on the last line, so a download cut short
# runs nothing rather than half the script.
main() {
	repo="udone-dev/cms"
	install_dir="${UDONE_INSTALL:-$HOME/.udone}"
	bin_dir="$install_dir/bin"

	case "$(uname -s)" in
	Linux) os=linux ;;
	Darwin) os=darwin ;;
	*) fail "unsupported system $(uname -s); on Windows run: irm https://cms.udone.dev/install.ps1 | iex" ;;
	esac
	case "$(uname -m)" in
	x86_64 | amd64) arch=amd64 ;;
	arm64 | aarch64) arch=arm64 ;;
	*) fail "unsupported processor $(uname -m)" ;;
	esac
	asset="udonecms-$os-$arch"

	if [ -n "${UDONE_CMS_VERSION:-}" ]; then
		base="https://github.com/$repo/releases/download/v${UDONE_CMS_VERSION#v}"
	else
		base="https://github.com/$repo/releases/latest/download"
	fi

	command -v curl >/dev/null 2>&1 || fail "curl is required"
	tmp="$(mktemp -d)"
	trap 'rm -rf "$tmp"' EXIT

	echo "Downloading $asset from $base"
	curl -fsSL -o "$tmp/$asset" "$base/$asset" || fail "download failed: $base/$asset"
	curl -fsSL -o "$tmp/SHA256SUMS" "$base/SHA256SUMS" || fail "download failed: $base/SHA256SUMS"

	expected="$(awk -v f="$asset" '$2 == f || $2 == "*" f { print $1 }' "$tmp/SHA256SUMS")"
	[ -n "$expected" ] || fail "SHA256SUMS has no entry for $asset"
	if command -v sha256sum >/dev/null 2>&1; then
		actual="$(sha256sum "$tmp/$asset" | awk '{ print $1 }')"
	else
		actual="$(shasum -a 256 "$tmp/$asset" | awk '{ print $1 }')"
	fi
	[ "$actual" = "$expected" ] || fail "checksum mismatch for $asset: expected $expected, got $actual"
	echo "Checksum OK"

	mkdir -p "$bin_dir"
	chmod +x "$tmp/$asset"
	mv "$tmp/$asset" "$bin_dir/udonecms"
	echo "Installed $("$bin_dir/udonecms" version) to $bin_dir/udonecms"
	echo "To verify where it was built: gh attestation verify $bin_dir/udonecms --repo $repo"

	case ":$PATH:" in
	*":$bin_dir:"*) ;;
	*)
		case "${SHELL:-}" in
		*/zsh) profile="$HOME/.zshrc" ;;
		*/bash) profile="$HOME/.bashrc" ;;
		*) profile="$HOME/.profile" ;;
		esac
		line="export PATH=\"$bin_dir:\$PATH\""
		echo "Adding $bin_dir to PATH in $profile"
		if ! grep -qsF "$line" "$profile"; then
			printf '\n# udone\n%s\n' "$line" >>"$profile"
		fi
		echo "Open a new terminal, or run: $line"
		;;
	esac

	if [ -e "$bin_dir/udone-cms" ]; then
		echo "udone-cms is now udonecms; you can delete $bin_dir/udone-cms"
	fi
	echo "Get started: cd my-site && udonecms serve"
}

main
