#!/usr/bin/env bash
set -euo pipefail

goos="${1:?goos is required}"
goarch="${2:?goarch is required}"
ext="${3:-}"

archive_name="${PLUGIN_ID}_${VERSION:?missing version}_${goos}_${goarch}.zip"

{
	echo "VERSION=$VERSION"
	echo "ARCHIVE_NAME=${archive_name}"
	if [[ -n "${ext}" ]]; then
		echo "LIB_NAME=${PLUGIN_ID}.${ext}"
	fi
} >> "${GITHUB_ENV}"
