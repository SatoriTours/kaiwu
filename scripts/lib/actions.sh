# Sourced by deploy.sh in the trusted LAN. Do not run downloaded scripts.
repository=SatoriTours/kaiwu
server=kaiwu-server-linux-amd64.tgz

verify_candidate() {
	local details
	[[ $DEPLOY_BRANCH == main ]] || return 1
	[[ $(gh api "repos/$repository/commits/main" --jq .sha) == "$sha" ]] || return 1
	details=$(gh api "repos/$repository/actions/runs/$run_id") || return 1
	jq -e --arg sha "$sha" --argjson id "$run_id" --argjson attempt "$attempt" \
		'.id==$id and .run_attempt==$attempt and .head_sha==$sha and .head_branch=="main"
		and .path==".github/workflows/release.yml" and .event=="push"
		and .status=="completed" and .conclusion=="success"' <<<"$details" >/dev/null
}

download_candidate() {
	local manifest=$work/kaiwu-manifest.json digest release
	release=$(gh api "repos/$repository/releases/tags/dev") || kaiwu_die "无法读取开发版"
	jq -e '.tag_name=="dev" and .prerelease and (.draft|not)' <<<"$release" >/dev/null ||
		kaiwu_die "开发版状态无效"
	gh release download dev -R "$repository" -p kaiwu-manifest.json -D "$work" ||
		kaiwu_die "下载开发版清单失败"
	jq -e --arg sha "$sha" --arg server "$server" \
		'.revision==$sha and .server==$server and (.serverSha256 | test("^[a-f0-9]{64}$"))' \
		"$manifest" >/dev/null || kaiwu_die "清单与本地 main 不一致"
	run_id=$(jq -er .runID "$manifest")
	attempt=$(jq -er .attempt "$manifest")
	[[ $run_id =~ ^[1-9][0-9]*$ && $attempt =~ ^[1-9][0-9]*$ ]] || kaiwu_die "运行编号无效"
	verify_candidate || kaiwu_die "未找到当前 main 的成功构建"
	gh run download "$run_id" -R "$repository" -n server -D "$work/out" ||
		kaiwu_die "下载 Actions 服务器产物失败，未改动目标"
	digest=$(sha256sum "$work/out/$server" | cut -d' ' -f1)
	[[ $digest == "$(jq -er .serverSha256 "$manifest")" ]] || kaiwu_die "服务器产物校验失败"
	mv "$work/out/$server" "$work/out/kaiwu-server.tgz"
	printf '%s  %s.tgz\n' "$digest" "$sha" > "$work/out/kaiwu-server.tgz.sha256"
}
