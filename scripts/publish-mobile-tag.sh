#!/usr/bin/env bash
# Send only an annotated tag. The mobile checkout never runs with the deploy key.
set -euo pipefail
version=${1:?expected X.Y.Z}
sha=${2:?expected agent SHA}
[[ $version =~ ^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$ && $sha =~ ^[0-9a-f]{40}$ ]] || {
    echo 'Invalid version or agent commit' >&2; exit 2;
}
: "${MOBILE_DEPLOY_KEY:?missing mobile deploy key}"
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
(umask 077; printf '%s\n' "$MOBILE_DEPLOY_KEY" >"$work/key")
unset MOBILE_DEPLOY_KEY
gh api meta --jq '.ssh_keys[] | "github.com " + .' >"$work/hosts"
test -s "$work/hosts"
export GIT_SSH_COMMAND="ssh -F /dev/null -i '$work/key' -o IdentitiesOnly=yes -o BatchMode=yes -o UserKnownHostsFile='$work/hosts' -o StrictHostKeyChecking=yes"
git clone --quiet --bare --no-tags --single-branch -b main git@github.com:coddy-project/coddy-mobile.git "$work/repo"
cd "$work/repo"
ref="refs/tags/$version"
message="Coddy Agent $version $sha"
existing=$(git ls-remote --refs origin "$ref")
if [[ -n $existing ]]; then
    git fetch --quiet origin "$ref:$ref"
    if [[ $(git cat-file -t "$ref") != tag || $(git tag -l --format='%(contents)' "$version") != "$message" ]] ||
        ! git merge-base --is-ancestor "$ref^{commit}" refs/heads/main; then
        echo "Conflicting mobile tag $version; refusing to move it" >&2
        exit 1
    fi
    echo "Mobile tag $version already exists. Retry missing assets in the mobile release workflow."
    exit 0
fi
git cat-file -e refs/heads/main:.github/workflows/release.yaml
git -c user.name='github-actions[bot]' -c user.email='41898282+github-actions[bot]@users.noreply.github.com' \
    tag -a "$version" -m "$message" refs/heads/main
git push origin "$ref:$ref"
