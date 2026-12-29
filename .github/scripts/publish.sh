#!/bin/bash
#
# Attach the files in the given directory to a GitHub release:
# - tag v*: to the release of that tag, which is created if there is none
# - otherwise: to the "snapshot" pre-release, whose tag is moved to the
#   built commit and whose old files are removed
#
# Needs GH_TOKEN with contents: write, GITHUB_REF and GITHUB_SHA.

set -euo pipefail

dir=${1:?usage: $0 <directory>}
(cd "$dir" && sha256sum parcp-desktop-* > checksums.txt && cat checksums.txt)
files=("$dir"/*)

if [[ $GITHUB_REF == refs/tags/v* ]]; then
	tag=${GITHUB_REF#refs/tags/}
	if ! gh release view "$tag" > /dev/null 2>&1; then
		prerelease=()
		# v1.2.0-rc1 and the like
		[[ $tag == *-* ]] && prerelease=(--prerelease)
		gh release create "$tag" --verify-tag --generate-notes \
			--title "PARCP Desktop ${tag#v}" ${prerelease[@]+"${prerelease[@]}"}
	fi
	gh release upload "$tag" "${files[@]}" --clobber
	exit 0
fi

tag=snapshot
notes="Development snapshot, built automatically from commit $GITHUB_SHA on $(date -u '+%Y-%m-%d %H:%M UTC')."

git push --force origin "$GITHUB_SHA:refs/tags/$tag"
if ! gh release view "$tag" > /dev/null 2>&1; then
	gh release create "$tag" --prerelease --verify-tag \
		--title "Development snapshot" --notes "$notes"
fi

# upload the new files before removing the old ones, so that the release
# never stays empty
old=$(gh release view "$tag" --json assets --jq '.assets[].name')
gh release upload "$tag" "${files[@]}" --clobber
for name in $old; do
	[ -e "$dir/$name" ] || gh release delete-asset "$tag" "$name" --yes
done
gh release edit "$tag" --prerelease --notes "$notes"
