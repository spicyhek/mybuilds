#!/usr/bin/env bash
# Tests the bump-gitops kustomization edits (lib.sh). Run: bash actions/bump-gitops/test.sh
set -uo pipefail

here="$(cd "$(dirname "$0")" && pwd)"
# shellcheck source=lib.sh
source "${here}/lib.sh"

work="$(mktemp -d)"
trap 'rm -rf "${work}"' EXIT
failures=0
d1="sha256:$(printf 'a%.0s' {1..64})"
target="{group: apps, version: v1, kind: Deployment, name: web}"

# check name expected-file actual-file
check() {
  if diff -u "$2" "$3" > "${work}/diff"; then
    echo "ok   $1"
  else
    echo "FAIL $1"
    cat "${work}/diff"
    failures=$((failures + 1))
  fi
}

# --- pin_digest: replaces newTag, keeps comments and the other entries.
cat > "${work}/k.yml" << 'EOF'
apiVersion: kustomize.config.k8s.io/v1beta1
kind: Kustomization

# The hash suffix restarts the pod.
configMapGenerator:
  - name: ghcr.io/owner/app
    files:
      - app.yml

images:
  - name: ghcr.io/owner/sidecar
    newTag: v2
  - name: ghcr.io/owner/app # the app
    newTag: sha-0123
  - name: ghcr.io/owner/other
    digest: sha256:old

patches:
  - path: other-patch.yml
EOF
cat > "${work}/want.yml" << EOF
apiVersion: kustomize.config.k8s.io/v1beta1
kind: Kustomization

# The hash suffix restarts the pod.
configMapGenerator:
  - name: ghcr.io/owner/app
    files:
      - app.yml

images:
  - name: ghcr.io/owner/sidecar
    newTag: v2
  - name: ghcr.io/owner/app # the app
    digest: ${d1}
  - name: ghcr.io/owner/other
    digest: sha256:old

patches:
  - path: release-patch.yml
    target: ${target}
  - path: other-patch.yml
EOF
pin_digest "${work}/k.yml" ghcr.io/owner/app "${d1}"
add_patch "${work}/k.yml" release-patch.yml "${target}"
check "pin replaces newTag; patch joins an existing list" "${work}/want.yml" "${work}/k.yml"

# --- Running both again changes nothing.
cp "${work}/k.yml" "${work}/again.yml"
pin_digest "${work}/again.yml" ghcr.io/owner/app "${d1}"
add_patch "${work}/again.yml" release-patch.yml "${target}"
check "a second run is a no-op" "${work}/k.yml" "${work}/again.yml"

# --- An entry with newName and no tag gets a digest at its end, before a
# trailing comment and blank line; newTag and digest together become one.
cat > "${work}/k.yml" << 'EOF'
images:
- name: "app"
  newName: registry.example.org/app

  # Trailing comment.
- name: two
  newTag: x
  digest: sha256:y
resources:
- deploy.yml
EOF
cat > "${work}/want.yml" << EOF
images:
- name: "app"
  newName: registry.example.org/app
  digest: ${d1}

  # Trailing comment.
- name: two
  digest: ${d1}
resources:
- deploy.yml

patches:
  - path: release-patch.yml
    target: ${target}
EOF
pin_digest "${work}/k.yml" app "${d1}"
pin_digest "${work}/k.yml" two "${d1}"
add_patch "${work}/k.yml" release-patch.yml "${target}"
check "digest added to a tagless entry; patches key created" "${work}/want.yml" "${work}/k.yml"

# --- The last entry of the file, without a trailing newline.
printf 'images:\n  - name: app' > "${work}/k.yml"
printf 'images:\n  - name: app\n    digest: %s\n' "${d1}" > "${work}/want.yml"
pin_digest "${work}/k.yml" app "${d1}"
check "digest added to the file's last entry" "${work}/want.yml" "${work}/k.yml"

# --- An unindented patches list keeps its style.
printf 'patches:\n- path: a.yml\n' > "${work}/k.yml"
printf 'patches:\n- path: release-patch.yml\n  target: %s\n- path: a.yml\n' "${target}" > "${work}/want.yml"
add_patch "${work}/k.yml" release-patch.yml "${target}"
check "patch item copies the list's indentation" "${work}/want.yml" "${work}/k.yml"

# --- An entry written without a target, as before 1.17.1, gets one; an
# entry with a target, before or after its path, is left alone.
cat > "${work}/k.yml" << 'EOF'
patches:
  - path: a.yml
  - path: "release-patch.yml"
    # comment inside the item
  - path: b.yml
EOF
cat > "${work}/want.yml" << EOF
patches:
  - path: a.yml
  - path: "release-patch.yml"
    # comment inside the item
    target: ${target}
  - path: b.yml
EOF
add_patch "${work}/k.yml" release-patch.yml "${target}"
check "an existing entry without a target gets one" "${work}/want.yml" "${work}/k.yml"

printf 'patches:\n- path: release-patch.yml\nresources:\n- d.yml\n' > "${work}/k.yml"
printf 'patches:\n- path: release-patch.yml\n  target: %s\nresources:\n- d.yml\n' "${target}" > "${work}/want.yml"
add_patch "${work}/k.yml" release-patch.yml "${target}"
check "the target goes before the next key" "${work}/want.yml" "${work}/k.yml"

printf 'patches:\n  - target: {kind: Deployment}\n    path: release-patch.yml\n' > "${work}/k.yml"
cp "${work}/k.yml" "${work}/want.yml"
add_patch "${work}/k.yml" release-patch.yml "${target}"
check "a hand-written target is kept" "${work}/want.yml" "${work}/k.yml"

printf 'patches:\n' > "${work}/k.yml"
printf 'patches:\n  - path: release-patch.yml\n    target: %s\n' "${target}" > "${work}/want.yml"
add_patch "${work}/k.yml" release-patch.yml "${target}"
check "an empty patches list gets the entry" "${work}/want.yml" "${work}/k.yml"

# --- A missing image fails and leaves the file alone.
printf 'images:\n  - name: app\n    newTag: x\n' > "${work}/k.yml"
cp "${work}/k.yml" "${work}/want.yml"
if pin_digest "${work}/k.yml" missing "${d1}"; then
  echo "FAIL a missing image must fail"
  failures=$((failures + 1))
else
  check "a missing image fails without changes" "${work}/want.yml" "${work}/k.yml"
fi

# --- The release patch, with and without a container.
DEPLOYMENT=web NAMESPACE=apps CONTAINER=server RELEASE_ID_ENV=RELEASE_ID LABEL_PREFIX=mybuilds.example.org \
  RELEASE_ID=web/0123456/production/7 DIGEST="${d1}" GITHUB_SHA=0123456789abcdef0123456789abcdef01234567 \
  write_release_patch "${work}/patch.yml"
cat > "${work}/want.yml" << EOF
# Rewritten by mybuilds' bump-gitops action on every promotion.
apiVersion: apps/v1
kind: Deployment
metadata:
  name: web
  namespace: apps
  annotations:
    mybuilds.example.org/release-id: "web/0123456/production/7"
    mybuilds.example.org/source-sha: "0123456789abcdef0123456789abcdef01234567"
    mybuilds.example.org/artifact-digest: "${d1}"
spec:
  template:
    metadata:
      annotations:
        mybuilds.example.org/release-id: "web/0123456/production/7"
        mybuilds.example.org/source-sha: "0123456789abcdef0123456789abcdef01234567"
        mybuilds.example.org/artifact-digest: "${d1}"
    spec:
      containers:
        - name: server
          env:
            - name: RELEASE_ID
              value: "web/0123456/production/7"
EOF
check "release patch with a container" "${work}/want.yml" "${work}/patch.yml"

DEPLOYMENT=web NAMESPACE=apps CONTAINER= RELEASE_ID_ENV=RELEASE_ID LABEL_PREFIX=mybuilds.example.org \
  RELEASE_ID=web/0123456/production/7 DIGEST="${d1}" GITHUB_SHA=0123456789abcdef0123456789abcdef01234567 \
  write_release_patch "${work}/patch.yml"
head -n 17 "${work}/want.yml" > "${work}/want-short.yml"
check "release patch without a container" "${work}/want-short.yml" "${work}/patch.yml"

if [ "${failures}" -gt 0 ]; then
  echo "${failures} failed"
  exit 1
fi
echo "all passed"
