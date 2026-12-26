#!/usr/bin/env bash
# Invoked only after both builds and signing succeed.
set -euo pipefail
[[ ${GITHUB_ACTIONS:-} == true && ${GITHUB_EVENT_NAME:-} == push ]]
. "$(dirname "$0")/lib/common.sh"
kaiwu_valid_sha "$GITHUB_SHA"
version=$(bash "$(dirname "$0")/version.sh")
apk=$(sed -n 's/^apk=//p' <<<"$version")
server=kaiwu-server-linux-amd64.tgz
repo="repos/$GITHUB_REPOSITORY"
export GH_REPO=$GITHUB_REPOSITORY
cd out
for file in "$apk" "$server"; do
	[[ -s $file && ! -L $file ]]
	sha256sum "$file" > "$file.sha256"
done
files=("$apk" "$apk.sha256" "$server" "$server.sha256" kaiwu-manifest.json)
jq -n --arg revision "$GITHUB_SHA" --argjson versionCode "$GITHUB_RUN_NUMBER" \
	--argjson runID "$GITHUB_RUN_ID" --argjson attempt "$GITHUB_RUN_ATTEMPT" \
	--arg apk "$apk" --arg apkSha256 "$(cut -d' ' -f1 "$apk.sha256")" \
	--arg server "$server" --arg serverSha256 "$(cut -d' ' -f1 "$server.sha256")" \
	'{revision:$revision,versionCode:$versionCode,runID:$runID,attempt:$attempt,
	apk:$apk,apkSha256:$apkSha256,server:$server,serverSha256:$serverSha256}' > kaiwu-manifest.json
notes=$(printf 'revision=%s\nversionCode=%s\nrunID=%s\nattempt=%s\n' \
	"$GITHUB_SHA" "$GITHUB_RUN_NUMBER" "$GITHUB_RUN_ID" "$GITHUB_RUN_ATTEMPT")
if [[ $GITHUB_REF == refs/tags/* ]]; then
	tag=${GITHUB_REF#refs/tags/}
	[[ $(gh api "$repo/commits/$tag" --jq .sha) == "$GITHUB_SHA" ]]
	gh release create "$tag" --verify-tag --title "$tag" --notes "$notes" "${files[@]}"
	exit
fi

check_main() {
	[[ $(gh api "$repo/commits/main" --jq .sha) == "$GITHUB_SHA" ]] ||
		kaiwu_die 'main 已更新，拒绝发布旧候选'
}
check_main
title="开发版 · ${GITHUB_SHA:0:12}"
id=$(gh api --paginate "$repo/releases?per_page=100" --jq '.[] | select(.tag_name=="dev") | .id')
if [[ -z $id ]]; then
	gh release create dev --target "$GITHUB_SHA" --title "$title" --notes "$notes" \
		--prerelease --latest=false "${files[@]}"
	exit
fi

# Keep the dev tag fixed. Never use --clobber, which deletes the old asset first.
[[ $id =~ ^[1-9][0-9]*$ ]]
release=$(gh api "$repo/releases/$id")
jq -e '.tag_name=="dev" and .prerelease and (.draft|not)' <<<"$release" >/dev/null
previous=$(jq -r .body <<<"$release" | tr -d '\r' | sed -n 's/^versionCode=//p')
[[ $previous =~ ^[1-9][0-9]*$ && $previous -le $GITHUB_RUN_NUMBER ]] ||
	kaiwu_die '拒绝覆盖未知或更新的开发版'
stamp=$GITHUB_RUN_ID-$GITHUB_RUN_ATTEMPT
asset_id() {
	jq -er --arg name "$2" '[.assets[] | select(.name==$name and .state=="uploaded") | .id]
		| if length==1 then .[0] else error("missing asset: "+$name) end' <<<"$1"
}
rename_asset() {
	gh api --silent -X PATCH "$repo/releases/assets/$1" -f name="$2"
}
old=()
staged=()
for file in "${files[@]}"; do
	old+=("$(asset_id "$release" "$file")")
	staged+=("stage-$stamp-$file")
	cp "$file" "stage-$stamp-$file"
done
gh release upload dev "${staged[@]}"
uploaded=$(gh api "$repo/releases/$id")
new=()
for file in "${staged[@]}"; do
	new+=("$(asset_id "$uploaded" "$file")")
done

# Each rename is a separate API request. Restore old names if a later request fails.
moved=0
switched=0
restore() {
	local i
	for ((i=switched-1; i>=0; i--)); do
		rename_asset "${new[i]}" "${staged[i]}" || echo "::error::无法撤回 ${files[i]}" >&2
	done
	for ((i=moved-1; i>=0; i--)); do
		rename_asset "${old[i]}" "${files[i]}" || echo "::error::无法恢复 ${files[i]}" >&2
	done
}
trap restore EXIT
check_main
for i in "${!files[@]}"; do
	rename_asset "${old[i]}" "old-$stamp-${files[i]}"
	moved=$((i+1))
	rename_asset "${new[i]}" "${files[i]}"
	switched=$((i+1))
done
check_main
gh release edit dev --title "$title" --notes "$notes" --prerelease --latest=false
trap - EXIT
for asset in "${old[@]}"; do
	gh api --silent -X DELETE "$repo/releases/assets/$asset" || echo "::warning::保留旧资产 $asset"
done
