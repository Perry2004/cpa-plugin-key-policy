#!/usr/bin/env bash
set -euo pipefail

if [[ "${GITHUB_EVENT_NAME:-}" == "push" ]]; then
	base=$(awk -F '"' '/^[[:space:]]*Version[[:space:]]*=/ {print $2; exit}' internal/plugin/types.go)
	prefix="v${base:?missing plugin version}-pyz."
	version=$(git for-each-ref --format='%(refname:strip=2) %(objectname) %(*objectname)' "refs/tags/$prefix*" |
		awk -v prefix="$prefix" -v sha="$GITHUB_SHA" '
			index($1, prefix) == 1 {
				n = substr($1, length(prefix) + 1)
				if (n !~ /^[0-9]+$/) next
				if ($2 == sha || $3 == sha) existing = $1
				if (n + 0 > max) max = n + 0
			}
			END { print substr(existing ? existing : prefix (max + 1), 2) }')
elif [[ "${GITHUB_REF_TYPE:-}" == "tag" && "${GITHUB_REF_NAME:-}" == v* ]]; then
	version="${GITHUB_REF_NAME#v}"
else
	version="0.0.0-dev"
fi

echo "version=$version" >> "$GITHUB_OUTPUT"
