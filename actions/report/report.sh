#!/usr/bin/env bash
# Builds one CI event from the action's inputs and sends it to mybuilds,
# signed with the CI event secret. The contract is mybuilds'
# docs/ingestion.md ("CI-signed events").
#
# Reporting never fails the release unless FAIL_ON_ERROR is true: a missing
# secret, an outage or a rejected body becomes a warning on the run, and the
# deploy carries on.
set -uo pipefail

fail_on_error="${FAIL_ON_ERROR:-false}"
type="${EVENT_TYPE:-}"

# give_up reports why the event was not sent and ends the step.
give_up() {
  if [ "${fail_on_error}" = "true" ]; then
    echo "::error::$1"
    exit 1
  fi
  echo "::warning::$1"
  exit 0
}

if [ -z "${type}" ]; then
  echo "No event to report"
  exit 0
fi
for tool in jq openssl curl; do
  command -v "${tool}" > /dev/null || give_up "${tool} is not installed; ${type} was not reported to mybuilds"
done
if [ -z "${MYBUILDS_URL:-}" ]; then
  give_up "The mybuilds url input is empty; ${type} was not reported to mybuilds"
fi
if [ -z "${MYBUILDS_CI_EVENT_SECRET:-}" ]; then
  give_up "The mybuilds secret is empty; ${type} was not reported to mybuilds"
fi

# <service>/<short sha>/<environment>/<run number>, as mybuilds checks it.
id_pattern='^([a-z0-9]([a-z0-9-]*[a-z0-9])?)/[0-9a-f]{7}/([a-z0-9]([a-z0-9-]*[a-z0-9])?)/[1-9][0-9]{0,9}$'
if [[ ! "${RELEASE_ID:-}" =~ ${id_pattern} ]]; then
  give_up "Release ID '${RELEASE_ID:-}' is not <service>/<short sha>/<environment>/<run number>; ${type} was not reported to mybuilds"
fi
service="${BASH_REMATCH[1]}"
environment="${BASH_REMATCH[3]}"

# need names inputs that this event type requires.
need() {
  local name value
  for name in "$@"; do
    value="${!name:-}"
    if [ -z "${value}" ]; then
      give_up "${type} needs the $(tr 'A-Z_' 'a-z-' <<< "${name}") input; it was not reported to mybuilds"
    fi
  done
}

common=(
  --arg type "${type}"
  --arg release_id "${RELEASE_ID}"
  --arg service "${service}"
  --arg environment "${environment}"
  --argjson run_id "${GITHUB_RUN_ID}"
  --argjson attempt "${GITHUB_RUN_ATTEMPT}"
  --arg now "$(date -u +%Y-%m-%dT%H:%M:%SZ)"
)

case "${type}" in
  release.published)
    need ARTIFACT ARTIFACT_DIGEST SOURCE_REPOSITORY SOURCE_SHA
    body="$(jq -cn "${common[@]}" \
      --arg repository "${SOURCE_REPOSITORY}" \
      --arg sha "${SOURCE_SHA}" \
      --arg artifact "${ARTIFACT}" \
      --arg digest "${ARTIFACT_DIGEST}" \
      --argjson run_number "${GITHUB_RUN_NUMBER}" \
      '{type: $type, release_id: $release_id, service: $service, environment: $environment,
        source_repository: $repository, source_sha: $sha,
        artifact: $artifact, artifact_digest: $digest,
        workflow_run_id: $run_id, workflow_run_number: $run_number,
        run_attempt: $attempt, drill: false, occurred_at: $now}')"
    ;;
  gitops.updated)
    need GITOPS_REPOSITORY GITOPS_SHA
    body="$(jq -cn "${common[@]}" \
      --arg gitops_repository "${GITOPS_REPOSITORY}" \
      --arg gitops_sha "${GITOPS_SHA}" \
      '{type: $type, release_id: $release_id, service: $service, environment: $environment,
        gitops_repository: $gitops_repository, gitops_sha: $gitops_sha,
        workflow_run_id: $run_id, run_attempt: $attempt, occurred_at: $now}')"
    ;;
  gitops.superseded)
    body="$(jq -cn "${common[@]}" \
      --arg superseded_by "${SUPERSEDED_BY:-}" \
      '{type: $type, release_id: $release_id, service: $service, environment: $environment,
        workflow_run_id: $run_id, run_attempt: $attempt, occurred_at: $now}
       + (if $superseded_by == "" then {} else {superseded_by: $superseded_by} end)')"
    ;;
  *)
    give_up "Unknown event type '${type}'; use release.published, gitops.updated or gitops.superseded"
    ;;
esac
if [ -z "${body}" ]; then
  give_up "Could not build the ${type} body; it was not reported to mybuilds"
fi

url="${MYBUILDS_URL%/}/api/v1/ci-events"
sig="sha256=$(printf '%s' "${body}" | openssl dgst -sha256 -hmac "${MYBUILDS_CI_EVENT_SECRET}" -r | cut -d' ' -f1)"
response="$(mktemp)"
errors="$(mktemp)"
trap 'rm -f "${response}" "${errors}"' EXIT

# curl retries only transient failures (timeouts, refused connections, 429
# and 5xx), and a resend of the same event is stored once, so retrying is
# safe. A 401 or 422 is final.
code="$(curl --silent --show-error \
  --max-time 10 --retry 5 --retry-connrefused --retry-delay 2 \
  -H "Content-Type: application/json" \
  -H "X-Mybuilds-Signature-256: ${sig}" \
  --data-binary "${body}" \
  --output "${response}" --write-out '%{http_code}' \
  "${url}" 2> "${errors}")"

if [[ "${code}" =~ ^2 ]]; then
  echo "Reported ${type} for ${RELEASE_ID} to mybuilds: $(cat "${response}")"
else
  give_up "Could not report ${type} for ${RELEASE_ID} to mybuilds (HTTP ${code:-000}): $({ cat "${response}"; tail -n 1 "${errors}"; } | tr '\n' ' ')"
fi
