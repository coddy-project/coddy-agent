#!/usr/bin/env bash
set -euo pipefail
script=$(cd "$(dirname "$0")" && pwd)/publish-mobile-tag.sh
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
export GIT_CONFIG_GLOBAL="$work/gitconfig" GIT_CONFIG_NOSYSTEM=1
repo=$work/mobile
git init --quiet -b main "$repo"
git config --global url."file://$repo".insteadOf git@github.com:coddy-project/coddy-mobile.git
git config --global user.name test
git config --global user.email test@example.org
mkdir -p "$repo/.github/workflows"
touch "$repo/.github/workflows/release.yaml"
git -C "$repo" add .
git -C "$repo" commit -qm initial
first=$(git -C "$repo" rev-parse HEAD)
# No SSH connection or real credentials in this test.
printf '#!/bin/sh\necho "github.com dummy"\n' > "$work/gh"
chmod +x "$work/gh"
export PATH="$work:$PATH" MOBILE_DEPLOY_KEY=dummy
"$script" 1.5.35 "$first"
git -C "$repo" commit -qm changed --allow-empty
"$script" 1.5.35 "$first"
test "$(git -C "$repo" rev-parse 'refs/tags/1.5.35^{commit}')" = "$first"
test "$(git -C "$repo" tag -l --format='%(contents:subject)' 1.5.35)" = "Coddy Agent 1.5.35 $first"
if "$script" 1.5.35 "$(git -C "$repo" rev-parse HEAD)"; then exit 1; fi
if "$script" '../main' "$first"; then exit 1; fi
if MOBILE_DEPLOY_KEY='' "$script" 1.5.36 "$first"; then exit 1; fi
git -C "$repo" rm -q .github/workflows/release.yaml
git -C "$repo" commit -qm 'Remove receiver'
if "$script" 1.5.36 "$first"; then exit 1; fi
test "$(git -C "$repo" tag -l)" = 1.5.35
echo 'Mobile tag delivery OK'
