#!/bin/sh
set -eu

REPO="012e/conf"
BINARY="conf"

err() {
	printf 'error: %s\n' "$1" >&2
	exit 1
}

need_cmd() {
	command -v "$1" >/dev/null 2>&1 || err "required command not found: $1"
}

detect_os() {
	case "$(uname -s)" in
	Linux) printf 'linux' ;;
	*) err "unsupported OS: $(uname -s) (only linux is currently supported)" ;;
	esac
}

detect_arch() {
	case "$(uname -m)" in
	x86_64 | amd64) printf 'amd64' ;;
	aarch64 | arm64) printf 'arm64' ;;
	*) err "unsupported architecture: $(uname -m) (supported: amd64, arm64)" ;;
	esac
}

resolve_version() {
	if [ -n "${VERSION:-}" ]; then
		case "$VERSION" in
		v*) printf '%s' "$VERSION" ;;
		*) printf 'v%s' "$VERSION" ;;
		esac
		return
	fi

	api_url="https://api.github.com/repos/${REPO}/releases/latest"
	tag="$(curl -fsSL "$api_url" | sed -n 's/.*"tag_name"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p' | head -n 1)"
	[ -n "$tag" ] || err "failed to determine latest release from ${api_url}"
	printf '%s' "$tag"
}

resolve_install_dir() {
	if [ -n "${INSTALL_DIR:-}" ]; then
		printf '%s' "$INSTALL_DIR"
		return
	fi

	if [ -d /usr/local/bin ] && [ -w /usr/local/bin ]; then
		printf '/usr/local/bin'
		return
	fi

	printf '%s/.local/bin' "$HOME"
}

verify_checksum() {
	checksums_file="$1"
	archive_name="$2"
	archive_path="$3"

	expected="$(grep " ${archive_name}$" "$checksums_file" | awk '{print $1}' | head -n 1)"
	[ -n "$expected" ] || err "checksum entry not found for ${archive_name}"

	if command -v sha256sum >/dev/null 2>&1; then
		actual="$(sha256sum "$archive_path" | awk '{print $1}')"
	elif command -v shasum >/dev/null 2>&1; then
		actual="$(shasum -a 256 "$archive_path" | awk '{print $1}')"
	else
		err "required command not found: sha256sum (or shasum)"
	fi

	[ "$expected" = "$actual" ] || err "checksum mismatch for ${archive_name}: expected ${expected}, got ${actual}"
}

main() {
	need_cmd curl
	need_cmd tar
	need_cmd mktemp
	need_cmd awk
	need_cmd sed
	need_cmd grep

	os="$(detect_os)"
	arch="$(detect_arch)"
	tag="$(resolve_version)"
	version="${tag#v}"

	archive="${BINARY}_${version}_${os}_${arch}.tar.gz"
	base_url="https://github.com/${REPO}/releases/download/${tag}"

	install_dir="$(resolve_install_dir)"
	mkdir -p "$install_dir"

	tmp_dir="$(mktemp -d)"
	trap 'rm -rf "$tmp_dir"' EXIT INT TERM

	printf 'Downloading %s %s (%s/%s)...\n' "$BINARY" "$tag" "$os" "$arch" >&2
	curl -fsSL "${base_url}/${archive}" -o "${tmp_dir}/${archive}"
	curl -fsSL "${base_url}/checksums.txt" -o "${tmp_dir}/checksums.txt"

	verify_checksum "${tmp_dir}/checksums.txt" "$archive" "${tmp_dir}/${archive}"

	tar -xzf "${tmp_dir}/${archive}" -C "$tmp_dir" "$BINARY"

	dest="${install_dir}/${BINARY}"
	if command -v install >/dev/null 2>&1; then
		install -m 755 "${tmp_dir}/${BINARY}" "$dest"
	else
		cp "${tmp_dir}/${BINARY}" "$dest"
		chmod 755 "$dest"
	fi

	printf 'Installed %s %s to %s\n' "$BINARY" "$tag" "$dest" >&2

	case ":${PATH}:" in
	*":${install_dir}:"*) ;;
	*) printf 'note: add %s to your PATH to run %s directly\n' "$install_dir" "$BINARY" >&2 ;;
	esac
}

main "$@"
