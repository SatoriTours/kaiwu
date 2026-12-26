#!/usr/bin/env bash
set -euo pipefail
if [[ "$GITHUB_REF" == refs/heads/main ]]; then
	printf 'channel=dev\nname=dev.%s\napk=kaiwu-dev.apk\n' "$GITHUB_RUN_NUMBER"
elif [[ "$GITHUB_REF" =~ ^refs/tags/v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$ ]]; then
	printf 'channel=stable\nname=%s\napk=kaiwu.apk\n' "${GITHUB_REF#refs/tags/v}"
else
	echo '只允许 main 或 vX.Y.Z 版本标签' >&2
	exit 1
fi
