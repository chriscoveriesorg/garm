#!/usr/bin/env bash
# Run from a temporary copy. Checking out the upstream commit removes this file.
set -euo pipefail

source_sha=$(git rev-parse HEAD)
test "$source_sha" = "$EXPECTED_SOURCE"
if [[ $GITHUB_EVENT_NAME == pull_request ]]; then
    REF=$REVIEWED_UPSTREAM
elif [[ $GITHUB_REF != refs/heads/main ]]; then
    # A branch build must use the exact revision tested by the pull request.
    test "$REF" = "$REVIEWED_UPSTREAM"
fi
cp -r cifast/patches "$RUNNER_TEMP/patches"
(
    cd "$RUNNER_TEMP/patches"
    while IFS= read -r patch; do
        [ -n "$patch" ] || continue
        sha256sum "$patch"
    done < series
) | tee "$RUNNER_TEMP/PATCH_SHA256SUMS"

git fetch --no-tags --quiet -- https://github.com/cloudbase/garm.git "$REF"
upstream=$(git rev-parse --verify 'FETCH_HEAD^{commit}')
if [[ $REF == "$REVIEWED_UPSTREAM" ]]; then
    test "$upstream" = "$REVIEWED_UPSTREAM"
fi
branch="update/${upstream:0:8}-$GITHUB_RUN_ID-$GITHUB_RUN_ATTEMPT"
git checkout -b "$branch" "$upstream"
git config user.name Chriscoveries
git config user.email chriscoveries@users.noreply.github.com
# Give both builds identical VCS metadata for the same patch sequence.
GIT_AUTHOR_DATE=$(git show -s --format=%cI HEAD)
export GIT_AUTHOR_DATE
export GIT_COMMITTER_DATE="$GIT_AUTHOR_DATE"
kept=()
dropped=()
while IFS= read -r patch; do
    [ -n "$patch" ] || continue
    file="$RUNNER_TEMP/patches/$patch"
    if [[ $upstream == "$REVIEWED_UPSTREAM" ]]; then
        git apply --index "$file"
    elif git apply -R --check "$file" 2>/dev/null; then
        dropped+=("$patch")
        continue
    else
        git apply --3way "$file"
    fi
    git commit -qm "cifast patch: $patch"
    kept+=("$patch")
done < "$RUNNER_TEMP/patches/series"
tree=$(git rev-parse 'HEAD^{tree}')
if [[ $upstream == "$REVIEWED_UPSTREAM" ]]; then
    test "${#kept[@]}" = 5
    test "$tree" = "$REVIEWED_TREE"
fi
{
    echo "patch_source_sha=$source_sha"
    echo "upstream_sha=$upstream"
    echo "sha8=${upstream:0:8}"
    echo "branch=$branch"
    echo "kept=${kept[*]}"
    echo "dropped=${dropped[*]}"
    echo "applied_sha=$(git rev-parse HEAD)"
    echo "applied_tree=$tree"
} | tee -a "$GITHUB_OUTPUT"
