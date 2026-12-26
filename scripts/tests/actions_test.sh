#!/usr/bin/env bash
# No credentials or network. Fake gh serves only this fixture's files.
set -euo pipefail
scripts="$(cd "$(dirname "$0")/.." && pwd)"
root=$(mktemp -d)
trap 'rm -rf "$root"' EXIT
cd "$root"
export GITHUB_ACTIONS=true GITHUB_RUN_ID=81 GITHUB_RUN_ATTEMPT=1 GITHUB_RUN_NUMBER=42
export GITHUB_REPOSITORY=SatoriTours/kaiwu GITHUB_EVENT_NAME=push GITHUB_REF=refs/heads/main
export GITHUB_SHA=1234567890123456789012345678901234567890
export FIXTURE=$root PATH="$root:$PATH"
unset GH_TOKEN GITHUB_TOKEN
mkdir -p out assets
printf 'server' >out/kaiwu-server-linux-amd64.tgz
printf 'signed' >out/kaiwu-dev.apk
cp out/kaiwu-dev.apk out/kaiwu.apk
fail() { echo "FAIL $*" >&2; exit 1; }
reject() { if "$@" >"$root/error" 2>&1; then fail "unexpected success: $*"; fi; }
for ref in refs/tags/v01.2.3 refs/tags/dev refs/tags/v1.2.3-beta refs/heads/other; do
	GITHUB_REF=$ref reject bash "$scripts/version.sh"
done
[[ $(bash "$scripts/version.sh") == $'channel=dev\nname=dev.42\napk=kaiwu-dev.apk' ]]
[[ $(GITHUB_REF=refs/tags/v1.2.3 bash "$scripts/version.sh") == $'channel=stable\nname=1.2.3\napk=kaiwu.apk' ]]

cat > gh <<'FAKE'
#!/usr/bin/env bash
set -euo pipefail
echo "$*" >> "$FIXTURE/calls"
a=$FIXTURE/assets
case "$1 $2" in
"release create") echo "$3" > "$FIXTURE/tag" ;;
"release upload")
	shift 3
	i=10
	for file in "$@"; do echo "$file" >"$a/$i"; i=$((i+1)); done ;;
"release edit")
	[[ ${FAULT:-} != edit ]]
	echo "edited" > "$FIXTURE/result" ;;
"release download")
	cp "$FIXTURE/out/kaiwu-manifest.json" "${!#}/"
	;;
"run download")
	cp "$FIXTURE/out/kaiwu-server-linux-amd64.tgz" "${!#}/"
	if [[ ${FAULT:-} == corrupt ]]; then echo broken >> "${!#}/kaiwu-server-linux-amd64.tgz"; fi ;;
"api --paginate") if [[ -f $a/1 ]]; then echo 1; fi ;;
"api --silent")
	id=${5##*/}
	if [[ $4 == DELETE ]]; then rm "$a/$id"; else echo "${7#name=}" >"$a/$id"; fi ;;
"api repos/"*)
	case "$2" in
	*/commits/*) if [[ ${FAULT:-} == old ]]; then echo other; else echo "$GITHUB_SHA"; fi ;;
	*/actions/runs/81)
		jq -n --arg sha "$GITHUB_SHA" --arg conclusion "${FAULT:-success}" \
			'{id:81,run_attempt:1,head_sha:$sha,head_branch:"main",path:".github/workflows/release.yml",event:"push",status:"completed",conclusion:$conclusion}' ;;
	*/releases/1|*/releases/tags/dev)
		for f in "$a"/*; do echo "${f##*/} $(cat "$f")"; done |
			jq -Rn '[inputs | split(" ") | {id:(.[0]|tonumber),name:.[1],state:"uploaded"}]
			| {assets:.,tag_name:"dev",prerelease:true,draft:false,body:"versionCode=41"}' ;;
	*) exit 9 ;;
	esac ;;
*) exit 10 ;;
esac
FAKE
chmod +x gh
GITHUB_REF=refs/tags/v1.2.3 bash "$scripts/publish.sh"
[[ $(cat tag) == v1.2.3 ]]
grep -q -- '--verify-tag' calls
FAULT=old reject bash "$scripts/publish.sh"
[[ $(cat tag) == v1.2.3 ]]
bash "$scripts/publish.sh"
[[ $(cat tag) == dev ]]
grep -q '^versionCode=42$' calls
names=(kaiwu-dev.apk kaiwu-dev.apk.sha256 kaiwu-server-linux-amd64.tgz kaiwu-server-linux-amd64.tgz.sha256 kaiwu-manifest.json)
for i in "${!names[@]}"; do echo "${names[i]}" > "assets/$((i+1))"; done
FAULT=edit reject bash "$scripts/publish.sh"
for i in "${!names[@]}"; do [[ $(cat "assets/$((i+1))") == "${names[i]}" ]]; done
bash "$scripts/publish.sh"
[[ $(cat result) == edited && ! -f assets/1 ]]
for i in "${!names[@]}"; do [[ $(cat "assets/$((i+10))") == "${names[i]}" ]]; done
! grep -q -- '--clobber' calls || fail clobber

. "$scripts/lib/common.sh"
. "$scripts/lib/actions.sh"
check() (
	set -e
	export FAULT=$1
	sha=$2 DEPLOY_BRANCH=main work="$root/check-$1"
	mkdir -p "$work/out"
	download_candidate
	verify_candidate
)
check '' "$GITHUB_SHA"
cmp out/kaiwu-server-linux-amd64.tgz check-/out/kaiwu-server.tgz
# Execute failure paths in a fresh shell so Bash cannot suppress errexit.
export -f check download_candidate verify_candidate kaiwu_die
export root repository server
reject bash -ec 'check stale wrong'
for fault in old failure corrupt; do reject bash -ec 'check "$1" "$GITHUB_SHA"' _ "$fault"; done
echo 'Actions trigger, publication, rollback and verified download tests passed'
