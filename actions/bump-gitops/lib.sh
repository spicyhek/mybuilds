#!/usr/bin/env bash
# The kustomization edits of the bump-gitops action, sourced by bump.sh and
# by test.sh. They use POSIX awk only and keep comments and formatting, so a
# promotion's diff is the lines it changes and nothing else.

# kustomization_file prints the kustomization in directory $1.
kustomization_file() {
  local name
  for name in kustomization.yml kustomization.yaml Kustomization; do
    if [ -f "$1/${name}" ]; then
      echo "$1/${name}"
      return 0
    fi
  done
  return 1
}

# pin_digest file image digest
#
# Sets the digest of the images entry named image, replacing its newTag or
# digest, or adding a digest when it has neither. Fails when no entry has
# that name.
pin_digest() {
  local file="$1" image="$2" digest="$3" out
  out="$(mktemp)"
  if ! awk -v image="${image}" -v digest="${digest}" '
    function indent(s) { match(s, /^[ \t]*/); return RLENGTH }
    function finish() {
      if (!done) print pad "digest: " digest
      printf "%s", held
      held = ""; entry = 0
    }
    {
      if (entry) {
        # Blank and comment lines wait, so a digest added at the end of
        # the entry goes before them.
        if ($0 ~ /^[ \t]*(#.*)?$/) { held = held $0 "\n"; next }
        if (indent($0) < keys) {
          finish()
        } else {
          printf "%s", held; held = ""
          if (indent($0) == keys && $0 ~ /^[ \t]*(newTag|digest):/) {
            if (!done) { print pad "digest: " digest; done = 1 }
            next
          }
          print; next
        }
      }
      # Only entries of the top-level images list are candidates; a
      # generator or patch can have the same name.
      if ($0 ~ /^[^ \t#-][^:]*:/) { section = $0; sub(/:.*/, "", section) }
      if (section == "images" && $0 ~ /^[ \t]*-[ \t]+name:/) {
        name = $0
        sub(/^[ \t]*-[ \t]+name:[ \t]*/, "", name)
        sub(/[ \t]+#.*$/, "", name)
        sub(/[ \t]+$/, "", name)
        if (name ~ /^".*"$/ || name ~ /^\047.*\047$/) name = substr(name, 2, length(name) - 2)
        if (name == image) {
          entry = 1; done = 0; found = 1
          keys = index($0, "name:") - 1
          pad = substr($0, 1, keys); gsub(/[^ \t]/, " ", pad)
        }
      }
      print
    }
    END {
      if (entry) finish()
      if (!found) exit 3
    }
  ' "${file}" > "${out}"; then
    rm -f "${out}"
    return 1
  fi
  mv "${out}" "${file}"
}

# add_patch file patch
#
# Lists patch under the kustomization's patches, unless it is listed.
add_patch() {
  local file="$1" patch="$2" out
  if grep -Eq "^[[:space:]]*-?[[:space:]]*path:[[:space:]]*['\"]?${patch//./\\.}['\"]?[[:space:]]*$" "${file}"; then
    return 0
  fi
  if ! grep -q '^patches:' "${file}"; then
    # A file without a trailing newline would join the new key to its last line.
    if [ -s "${file}" ] && [ -n "$(tail -c 1 "${file}")" ]; then
      echo >> "${file}"
    fi
    printf '\npatches:\n  - path: %s\n' "${patch}" >> "${file}"
    return 0
  fi
  out="$(mktemp)"
  # The new item copies the indentation of the list's first item.
  awk -v patch="${patch}" '
    pending && $0 !~ /^[ \t]*(#.*)?$/ {
      item = "  - "
      if ($0 ~ /^[ \t]*- /) { match($0, /^[ \t]*- /); item = substr($0, 1, RLENGTH) }
      print item "path: " patch
      pending = 0
    }
    { print }
    /^patches:[ \t]*$/ { pending = 1 }
    END { if (pending) print "  - path: " patch }
  ' "${file}" > "${out}"
  mv "${out}" "${file}"
}

# write_release_patch file
#
# Writes the strategic merge patch that puts the release ID on the
# Deployment and its pod template, where mybuilds' runtime watch reads it,
# and, with CONTAINER set, into that container's environment. Reads
# DEPLOYMENT, NAMESPACE, CONTAINER, RELEASE_ID_ENV, LABEL_PREFIX,
# RELEASE_ID, DIGEST and GITHUB_SHA.
write_release_patch() {
  local file="$1" annotations
  annotations="$(printf '%s/release-id: "%s"\n%s/source-sha: "%s"\n%s/artifact-digest: "%s"' \
    "${LABEL_PREFIX}" "${RELEASE_ID}" "${LABEL_PREFIX}" "${GITHUB_SHA}" "${LABEL_PREFIX}" "${DIGEST}")"
  {
    echo "# Rewritten by mybuilds' bump-gitops action on every promotion."
    echo "apiVersion: apps/v1"
    echo "kind: Deployment"
    echo "metadata:"
    echo "  name: ${DEPLOYMENT}"
    echo "  namespace: ${NAMESPACE}"
    echo "  annotations:"
    sed 's/^/    /' <<< "${annotations}"
    echo "spec:"
    echo "  template:"
    echo "    metadata:"
    echo "      annotations:"
    sed 's/^/        /' <<< "${annotations}"
    if [ -n "${CONTAINER}" ]; then
      echo "    spec:"
      echo "      containers:"
      echo "        - name: ${CONTAINER}"
      echo "          env:"
      echo "            - name: ${RELEASE_ID_ENV}"
      echo "              value: \"${RELEASE_ID}\""
    fi
  } > "${file}"
}
