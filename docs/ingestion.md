# Ingestion contracts

mybuilds accepts three kinds of push event. Each endpoint authenticates the
request before parsing it, stores one normalized event per delivery, and
re-projects the releases the event touches. See the plan, sections 8, 13 and
14.

| Endpoint | Sender | Authentication | Idempotency key |
| --- | --- | --- | --- |
| `POST /hooks/github` | GitHub repository webhook | `X-Hub-Signature-256` HMAC | `X-GitHub-Delivery` |
| `POST /api/v1/ci-events` | Release workflow steps | `X-Mybuilds-Signature-256` HMAC | `<type>/<release_id>/<run_attempt>` |
| `POST /hooks/argocd` | Argo CD Notifications | `Authorization: Bearer <token>` | SHA-256 of the body |

Responses:

| Status | Meaning |
| --- | --- |
| `202` | Stored. The body names the event ID and the releases it touched. |
| `200` | Valid but not stored: a duplicate delivery, or one mybuilds does not track (`ping`, a pull request run, another workflow). The body gives the reason. |
| `401` | Missing or wrong signature or token. Nothing is parsed. |
| `413` | Body over 1 MiB. |
| `422` | Authenticated but invalid, such as a release ID that does not match its fields. |
| `503` | The endpoint's secret is not configured. |

In production, a Cloudflare Worker on the same paths receives each request
first, checks its size and signature the same way, and queues it; mybuilds
drains the queue and checks the signature again ([`buffer.md`](buffer.md)).
The Worker answers `202 {"outcome": "queued"}`, or the same `401`, `413` and
`503` as below. The statuses below are mybuilds' own, which a sender sees
when the Worker is not in front.

A stored event is acknowledged even if re-projecting fails; the failure is
logged, counted in `mybuilds_projection_errors_total`, and repaired by the
next event of that release or by the rebuild at startup.

## GitHub

Repository webhook on each tracked source repository:

- Payload URL: `https://mybuilds.brendanmanley.com/hooks/github`
- Content type: `application/json`
- Secret: the value of `MYBUILDS_GITHUB_WEBHOOK_SECRET`
- Events: **Workflow runs** and **Workflow jobs** only

Only runs of the workflow named in the service map, triggered by a push to
its branch, become releases. Jobs are linked to their release by run ID.
Runner names and IDs, log URLs and HTML URLs are dropped before storage.

From a run's `head_commit`, only the message's subject line and the author's
name are kept, as `commit_subject` and `commit_author`. For a pull request's
merge commit ("Merge pull request #18 from owner/branch"), the subject is the
pull request's title from the message body instead, written as GitHub writes
a squash merge: "Version numbering and changelog (#18)". The release shows
them as its `source_subject` and `source_author`, the way a config release
shows its GitOps commit ([`config-releases.md`](config-releases.md)). The
rest of the message, email addresses and the committer are dropped. Runs
stored before these fields were kept have neither, and their releases show
the release ID instead.

### Following steps of running jobs

GitHub sends a `workflow_job` webhook when a job is queued, starts and
completes, never when a step does. The `in_progress` webhook carries the
steps as they stood when the job started, so on its own a release shows the
job's second or third step running until the job ends. Release
`mynids/09f36c4/production/35` showed "Set up Node for dashboard tests" for
the ten minutes its tests and image build took.

With `MYBUILDS_GITHUB_TOKEN` set, mybuilds polls each running job of a
release run with `GET /repos/{owner}/{repo}/actions/jobs/{job_id}`:

- A job is polled every 10 seconds from its `in_progress` webhook until a
  `completed` one is stored, for at most 6 hours. Jobs of runs that are not
  releases are never polled.
- Each change in the job's steps is stored as a `github.workflow_job` event
  with `"action": "polled"`, the delivery ID `poll/<job_id>/<hash>`, and the
  time of its latest step change. The same allowlist applies as for
  webhooks. The projection folds it like a webhook, and a late webhook never
  takes a job back to fewer steps.
- If the job finishes between polls, the poll records `completed` even when
  the webhook is lost.
- Polls send `If-None-Match`, so an unchanged job costs a `304`, which GitHub
  does not count against an authenticated rate limit (it does count without
  a token, whose 60 requests an hour would not last one build). A rate-limit response pauses all
  polling until its reset; a `404` (deleted run) stops polling that job.
- `mybuilds_github_job_polls_total{result}` counts `changed`, `unchanged`,
  `gone`, `rate_limited` and `error`.

The token needs only read access to Actions: a fine-grained personal access
token limited to the tracked repositories, with **Actions: Read-only**
(Metadata: Read-only is implied). It is sent only to `api.github.com` and
never logged. Without it, steps update only at a job's start and end.

## CI-signed events

The release workflow sends one JSON body per event. Unknown fields are
rejected, so a typo fails the step instead of losing data. `release_id`
must match `service`, `environment`, the short source SHA and the run
number, and the service must be in the service map.

`release.published`, after the image is pushed and its digest resolved:

```json
{
  "type": "release.published",
  "release_id": "personal-site/ce61154/production/11",
  "service": "personal-site",
  "environment": "production",
  "source_repository": "spicyhek/homelab-hosted-personal-site",
  "source_sha": "ce61154e05756b0a7e40311de30dccaa0273f305",
  "artifact": "ghcr.io/spicyhek/homelab-hosted-personal-site",
  "artifact_digest": "sha256:9785af09091041a492b423d2aa88d98df1f980b5a056c055590d4b889bf092a5",
  "workflow_run_id": 42475748808,
  "workflow_run_number": 11,
  "run_attempt": 1,
  "drill": false,
  "occurred_at": "2026-11-08T11:27:02Z"
}
```

`drill` and `drill_scenario` stay in the contract so existing senders keep working: send
`"drill": false` and leave `drill_scenario` out. mybuilds stores them but no longer shows drills.

`gitops.updated`, after the bump pull request is squash-merged.
`gitops_sha` is the squash commit on `main`, the revision Argo CD syncs:

```json
{
  "type": "gitops.updated",
  "release_id": "personal-site/ce61154/production/11",
  "service": "personal-site",
  "environment": "production",
  "gitops_repository": "spicyhek/homelab-infra",
  "gitops_sha": "f8c9de901999c2984662a926a18e31a531fd7821",
  "workflow_run_id": 42475748808,
  "run_attempt": 1,
  "occurred_at": "2026-11-08T11:27:28Z"
}
```

`gitops.superseded`, when the bump job skips the promotion because a newer
commit is on the source branch. `superseded_by` is optional:

```json
{
  "type": "gitops.superseded",
  "release_id": "personal-site/ce61154/production/11",
  "service": "personal-site",
  "environment": "production",
  "superseded_by": "0123456789abcdef0123456789abcdef01234567",
  "workflow_run_id": 42475748808,
  "run_attempt": 1,
  "occurred_at": "2026-11-08T11:27:18Z"
}
```

From a GitHub Actions workflow, the [`report` action](actions.md) builds,
signs and sends each of these. Sending one by hand from a workflow step
looks like this. The body is signed exactly as sent, and `--retry` is safe
because a resend of the same event is a duplicate:

```bash
set -euo pipefail
body="$(jq -cn \
  --arg release_id "${RELEASE_ID}" \
  --arg sha "${GITHUB_SHA}" \
  --arg digest "${DIGEST}" \
  --argjson run_id "${GITHUB_RUN_ID}" \
  --argjson run_number "${GITHUB_RUN_NUMBER}" \
  --argjson attempt "${GITHUB_RUN_ATTEMPT}" \
  --arg now "$(date -u +%Y-%m-%dT%H:%M:%SZ)" \
  '{type: "release.published", release_id: $release_id,
    service: "personal-site", environment: "production",
    source_repository: "spicyhek/homelab-hosted-personal-site", source_sha: $sha,
    artifact: "ghcr.io/spicyhek/homelab-hosted-personal-site", artifact_digest: $digest,
    workflow_run_id: $run_id, workflow_run_number: $run_number, run_attempt: $attempt,
    drill: false, occurred_at: $now}')"
sig="sha256=$(printf '%s' "${body}" | openssl dgst -sha256 -hmac "${MYBUILDS_CI_EVENT_SECRET}" -r | cut -d' ' -f1)"
curl --fail-with-body --silent --show-error \
  --retry 5 --retry-all-errors --retry-delay 2 \
  -H "Content-Type: application/json" \
  -H "X-Mybuilds-Signature-256: ${sig}" \
  --data-binary "${body}" \
  https://mybuilds.brendanmanley.com/api/v1/ci-events
```

## Argo CD Notifications

The configuration lives in homelab-infra's
[`k8s/argocd/notifications/argocd-notifications-cm.yml`](https://github.com/spicyhek/homelab-infra/blob/main/k8s/argocd/notifications/argocd-notifications-cm.yml),
synced by the `argocd-notifications` Application. In short:

- The `mybuilds` webhook service posts to the public URL
  (`https://mybuilds.brendanmanley.com/hooks/argocd`), where the Worker
  queues the notification, so one sent while mybuilds is restarting is kept.
  Argo CD sends from inside the cluster, so the tunnel is not on that path;
  without the Worker, the request reaches mybuilds through the tunnel
  instead. Its bearer token is the
  `mybuilds-argocd-token` key of `argocd-notifications-secret`, the same value
  as `MYBUILDS_ARGOCD_TOKEN`.
- Four triggers, `mybuilds-on-sync-running`, `-on-sync-succeeded`,
  `-on-sync-failed` and `-on-health-degraded`, each send the template of the
  same name. Argo CD templates do not know which trigger fired, so each
  template writes its own `trigger` value. The `mybuilds-` prefix keeps an
  Application subscribed to another service from receiving these bodies.
- Sync triggers fire once per revision (`oncePer`), so self-heal re-syncs of
  the same commit are not resent.
- An Application subscribes with one annotation per trigger:
  `notifications.argoproj.io/subscribe.mybuilds-on-sync-succeeded.mybuilds: ""`
  and so on.

Only the service's own Application counts as evidence; syncs of the same
commit by the root `homelab-apps` Application are stored but ignored. The sync
template, abridged:

```yaml
template.mybuilds-on-sync-succeeded: |
  webhook:
    mybuilds:
      method: POST
      body: |
        {{- $op := .app.status.operationState -}}
        {{- $rev := $op.operation.sync.revision -}}
        {{- with $op.syncResult }}{{ $rev = .revision }}{{ end -}}
        {
          "trigger": "on-sync-succeeded",
          "application": "{{.app.metadata.name}}",
          "revision": "{{$rev}}",
          "sync_status": "{{.app.status.sync.status}}",
          "health_status": "{{.app.status.health.status}}",
          "operation_phase": "{{$op.phase}}",
          "started_at": "{{$op.startedAt}}",
          "finished_at": "{{$op.finishedAt}}",
          "commit_message": {{toJson (call .repo.GetCommitMetadata $rev).Message}},
          "commit_author": {{toJson (call .repo.GetCommitMetadata $rev).Author}}
        }
```

The revision is the resolved commit from `syncResult` once the sync has one,
and the operation's target revision before that. The health template sends
`.app.status.sync.revision` and no operation fields.

The payload fields:

| Field | Required | Notes |
| --- | --- | --- |
| `trigger` | yes | `on-sync-running`, `on-sync-succeeded`, `on-sync-failed` or `on-health-degraded` |
| `application` | yes | Argo CD Application name; compared with the service map |
| `revision` | yes | Full GitOps commit SHA |
| `sync_status`, `health_status`, `operation_phase` | no | Shown in the Sync step |
| `started_at`, `finished_at` | no | RFC 3339; empty, `<nil>` or `<no value>` mean absent |
| `commit_message` | no | Only the subject line and a `Release-Id:` trailer are kept. A sync of a service's own Application whose commit has no trailer names a config release ([`config-releases.md`](config-releases.md)) |
| `commit_author` | no | For display of config releases (plan section 8.7) |

`on-health-degraded` is stored for the Rollout stage (M2) and does not change
Reconcile.
