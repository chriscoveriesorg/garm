#!/usr/bin/env bash
set -euo pipefail
test "$(go env GOVERSION)" = go1.27.5
test "$(git rev-parse 'HEAD^{tree}')" = "$APPLIED_TREE"
sudo apt-get update
sudo apt-get install -y libbtrfs-dev build-essential apg jq
# Keep any files written by tests out of the build checkout.
git clone --quiet --local --no-hardlinks . "$RUNNER_TEMP/test-source"
(
    cd "$RUNNER_TEMP/test-source"
    test "$(git rev-parse 'HEAD^{tree}')" = "$APPLIED_TREE"
    make go-test TEST_ARGS="-parallel=4"
)
# Do not build from sources modified by the test suite.
git diff --exit-code HEAD --
test -z "$(git ls-files --others --exclude-standard)"
VERSION="$UPSTREAM_SHA" make build
sha256sum bin/garm bin/garm-cli
