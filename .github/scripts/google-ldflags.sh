#!/usr/bin/env bash
# Print the Go linker flags that embed the Google desktop OAuth client.
# Prints nothing when neither value is configured, so a package can still be
# built without Google sign-in. Fails when only one of the pair is set.
set -euo pipefail

id=${GOOGLE_CLIENT_ID:-}
secret=${GOOGLE_CLIENT_SECRET:-}

if [[ -z "$id" && -z "$secret" ]]; then
	exit 0
fi
if [[ -z "$id" || -z "$secret" ]]; then
	echo "Set both KASANE_GOOGLE_CLIENT_ID and KASANE_GOOGLE_CLIENT_SECRET." >&2
	exit 1
fi

printf '%s\n' "-X main.googleClientID=$id -X main.googleClientSecret=$secret"
