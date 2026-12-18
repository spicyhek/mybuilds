# mybuilds doctor

A release passes through seven stages, and each is fed by a connection
outside mybuilds: a GitHub webhook, the release workflow's reports, Argo CD
Notifications, the runtime watch's access and labels, and each service's
health check. When one is missing, its stage stays `unknown` and nothing
else says why. `mybuilds doctor` checks every connection and names the
missing one, with what to change.

## Run it

In the cluster, from the mybuilds container itself:

```bash
kubectl -n mybuilds exec deploy/mybuilds -c mybuilds -- /mybuilds doctor
```

From your machine, through a port-forward to the metrics port:

```bash
kubectl -n mybuilds port-forward svc/mybuilds 9090:9090
curl -s localhost:9090/doctor
```

`mybuilds doctor -url http://localhost:9090` prints the same, from a local
build (`go run ./cmd/server doctor -url ...`). `-json` prints the report as
JSON. The command exits 1 when a check fails and 2 when it cannot reach
the server, so a script can gate on it.

The report is served on the metrics listener (`MYBUILDS_METRICS_LISTEN`,
port 9090) only, never through the public route: it names the secrets that
are missing and why senders are rejected. `GET /doctor` returns text, or
JSON with `?format=json`.

## What it checks

Each check is `ok`, `warn`, `FAIL`, or `skip` (does not apply, or is
blocked by a server check above it). Warnings and failures carry a hint.

### Server

| Check | Fails or warns when |
| --- | --- |
| Mode | Fixture mode is on. |
| Service map | It is empty: nothing is tracked. |
| Database | It does not answer. |
| GitHub webhooks, CI events, Argo CD notifications | The endpoint's secret is not set (`503` to senders). A sender was rejected with `401` more recently than any request was accepted: its secret differs from mybuilds'. A newer `422` means its payload does not match the contract. |
| Runtime watch | A namespace cannot be listed, such as for missing RBAC, with the API server's error. |
| Verifier | It is off, so Verify stays unknown. |
| Job poller | Off (a skip): running jobs show only their start and end until `MYBUILDS_GITHUB_TOKEN` is set. |

What the endpoints received is counted from the server's start, in memory:
a restart clears it, and a sender that has not sent since then shows
nothing yet.

### Each service

| Check | Reads | Warns or fails when |
| --- | --- | --- |
| Workflow runs | Stored `workflow_run` events of the service's releases | None arrived. If a run of the repository was ignored, the reason is shown, such as a workflow path the map does not name. |
| Workflow jobs | Stored `workflow_job` events | Runs arrive but jobs do not: the webhook lacks the Workflow jobs event. |
| Release report, GitOps report | Stored CI events | Runs arrive but the report does not: the workflow lacks the report step, or its step's warnings say why it failed. |
| Argo CD sync | Notifications naming `argocd_application` | None arrived: the Application is not subscribed. Some arrived but none matched a release: Argo CD syncs a revision other than the commit `bump-gitops` reports. |
| Workload | The runtime watch's cache | The Deployment is not seen with `<prefix>/managed=true`, or its pod template has no `<prefix>/release-id` annotation. |
| Public check | One request to `verify.url`, from the pod | It fails, answers a status the map does not allow, has no `X-Release-ID` header, or fails `health_body`. |
| Latest release | The newest application release | There is none yet, or some of its stages are `unknown`. |

A new service with no release yet shows warnings until its first push to
the release branch; that run is the end-to-end test.

The public check is the only request doctor makes. Everything else it reads
from what the server already has.
