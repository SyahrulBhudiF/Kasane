#!/usr/bin/env bash
set -euo pipefail

if [[ ${1:-} == --help ]]; then
	echo 'Usage: package-smoke.sh <kasane-binary> [screenshot.png] [metrics.txt]'
	echo 'Launch a packaged Kasane binary under Xvfb and record startup, idle RSS, idle CPU, and a window capture.'
	exit 0
fi
if (($# < 1 || $# > 3)); then
	echo 'Expected a binary and optional screenshot/metrics paths.' >&2
	exit 2
fi

binary=$(realpath -e -- "$1")
screenshot=$(realpath -m -- "${2:-.amp/in/artifacts/release/kasane-packaged.png}")
metrics=$(realpath -m -- "${3:-.amp/in/artifacts/release/metrics.txt}")
for tool in xvfb-run xdotool import ps awk getconf; do
	if ! command -v "$tool" >/dev/null; then
		echo "Missing $tool. Run .agents/setup in the orb." >&2
		exit 1
	fi
done

tmp=$(mktemp -d)
trap 'rm -rf -- "$tmp"' EXIT
mkdir -p -- "$(dirname -- "$screenshot")" "$(dirname -- "$metrics")"

timeout 60s xvfb-run -a -s '-screen 0 1100x750x24' bash -eu -o pipefail -c '
	start=$(date +%s%N)
	GDK_BACKEND=x11 LIBGL_ALWAYS_SOFTWARE=1 XDG_CONFIG_HOME="$1/config" \
		XDG_CACHE_HOME="$1/cache" XDG_DATA_HOME="$1/data" XDG_STATE_HOME="$1/state" \
		"$3" >"$1/packaged.log" 2>&1 &
	pid=$!
	trap '\''kill "$pid" 2>/dev/null || true; wait "$pid" 2>/dev/null || true'\'' EXIT
	if ! window=$(timeout 15s xdotool search --sync --limit 1 --onlyvisible --name "^Kasane$"); then
		cat "$1/packaged.log" >&2
		echo "Packaged Kasane did not map a visible window" >&2
		exit 1
	fi
	mapped=$(date +%s%N)
	sleep 2
	read -r u1 s1 < <(awk "{ print \$14, \$15 }" "/proc/$pid/stat")
	rss=$(ps -o rss= -p "$pid" | tr -d " ")
	sleep 5
	read -r u2 s2 < <(awk "{ print \$14, \$15 }" "/proc/$pid/stat")
	hz=$(getconf CLK_TCK)
	ticks=$(( (u2+s2) - (u1+s1) ))
	printf "startup_ms=%d\n" "$(( (mapped-start)/1000000 ))"
	printf "idle_rss_kb=%s\n" "$rss"
	printf "idle_cpu_percent_5s=%s\n" "$(awk -v t="$ticks" -v hz="$hz" "BEGIN { printf \"%.2f\", t*100/(hz*5) }")"
	import -window "$window" "$2"
' _ "$tmp" "$screenshot" "$binary" >"$metrics"
cat "$metrics"
