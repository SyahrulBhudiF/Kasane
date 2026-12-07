#!/usr/bin/env bash
set -euo pipefail

if [[ ${1:-} == --help ]]; then
	echo 'Usage: native-smoke.sh [screenshot.png] — launch and capture Kasane under Xvfb on Linux.'
	exit 0
fi
if (($# > 1)); then echo 'Expected at most one screenshot path.' >&2; exit 2; fi
out=$(realpath -m -- "${1:-.amp/in/artifacts/kasane-overview.png}")
cd -- "$(dirname -- "${BASH_SOURCE[0]}")/../../../.."

for tool in bazel xvfb-run xdotool import; do
	if ! command -v "$tool" >/dev/null; then
		echo "Missing $tool. Run .agents/setup in the orb." >&2
		exit 1
	fi
done

bazel build //:kasane
binary=$(bazel cquery //:kasane --output=files)
binary=$(realpath -e -- "$binary")
tmp=$(mktemp -d)
trap 'rm -rf -- "$tmp"' EXIT
mkdir -p -- "$(dirname -- "$out")"
timeout 30s xvfb-run -a -s '-screen 0 1100x750x24' bash -eu -o pipefail -c '
	GDK_BACKEND=x11 LIBGL_ALWAYS_SOFTWARE=1 XDG_CONFIG_HOME="$1/config" \
		XDG_CACHE_HOME="$1/cache" XDG_DATA_HOME="$1/data" XDG_STATE_HOME="$1/state" \
		"$3" >"$1/native.log" 2>&1 &
	pid=$!
	trap '\''kill "$pid" 2>/dev/null || true; wait "$pid" 2>/dev/null || true'\'' EXIT
	if ! window=$(timeout 15s xdotool search --sync --limit 1 --onlyvisible --name "^Kasane$"); then
		cat "$1/native.log" >&2
		echo "Kasane did not map a visible window" >&2
		exit 1
	fi
	# GTK can map the shell before MyGo paints the first frame.
	sleep 1
	import -window "$window" "$2"
	printf "Mapped native Kasane window; screenshot: %s\n" "$2"
' _ "$tmp" "$out" "$binary"
