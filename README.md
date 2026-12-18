# mybuilds

Self-hosted delivery tracking for the homelab K3s cluster. One release is
followed from commit to image digest to GitOps commit to running pod to a
verified public response, with each stage backed by its own evidence. A green
CI run, an Argo CD sync, a Ready pod and a passing public check are four
separate facts; mybuilds never treats one as proof of another.

**Status: M4, tracking itself, with the ingestion buffer.** The server receives signed GitHub, CI and Argo
CD events, watches its workloads through read-only Kubernetes informers,
checks each release's public URL, stores every delivery, observation and
check once, projects releases from Source through Verify, streams changes
over SSE and serves the React pipeline view. It runs on the cluster it
watches. Human edits in homelab-infra become config releases with their own
rollout and verification. Every release has a shareable URL,
`/releases/{release_id}`, the history screen at `/history` filters them
all, and any release can be replayed from its recorded events. mybuilds
tracks its own releases the same way ([`docs/self-tracking.md`](docs/self-tracking.md)). `demo/index.html` is the standalone UI prototype the view was built
from.

## Layout

```text
cmd/server             entry point: two listeners, graceful shutdown
cmd/record-release     saves a release's events from a running mybuilds as a test fixture
internal/config        MYBUILDS_* environment variables
internal/storage       SQLite (WAL), versioned migrations, release queries
internal/events        normalized event types
internal/ingest        authenticate, translate, store, re-project
  github, ci, argocd   one translator per provider
  verify               HMAC and bearer-token checks
  queue                the ingestion buffer's consumer (SQS)
internal/kube          read-only informers: Deployments, ReplicaSets, Pods
internal/verifier      public checks after Rollout
internal/releases      release model, correlation and the projector
internal/services      service map: repositories, workflows, jobs, apps
internal/httpapi       health, read API, SSE stream, ingestion routes, static files, metrics
internal/fixtures      sample releases and the recorded release replayed in fixture mode
web/                   React + TypeScript frontend (Vite); dist/ is embedded into the binary
worker/                Cloudflare Worker: the ingestion buffer's receiver
actions/               GitHub Actions for tracked repositories: report, bump-gitops
charts/mybuilds/       Helm chart for installing mybuilds on another cluster
docs/ingestion.md      the three ingestion contracts
docs/runtime.md        the runtime watch and the Rollout stage
docs/verification.md   the verifier and the Verify stage
docs/config-releases.md config releases: GitOps commits no CI run made
docs/replay.md         the timeline endpoint and replay
docs/self-tracking.md  how mybuilds tracks its own releases
docs/buffer.md         the off-cluster ingestion buffer: Worker, SQS, consumer
docs/actions.md        reporting and promoting from another repository's release workflow
docs/doctor.md         mybuilds doctor: which connection is missing
demo/                  standalone UI prototype
```

## How events become releases

Every delivery is authenticated, translated into an allowlisted event and
stored once; `(provider, delivery ID)` is unique, so redeliveries are dropped.
The projector then rebuilds each affected release from all of its events,
ordered by provider timestamp rather than arrival, so out-of-order and
duplicate deliveries give the same result. Events find their release through
three keys: the release ID (CI events and workflow runs), the GitHub run ID
(workflow jobs) and the GitOps commit (Argo CD syncs). At startup every
release is rebuilt from its events, so a projector change applies to history.

Each stage completes only on its own evidence (plan section 5.5): Source on
the workflow run, Build on the signed release manifest or its job's steps,
Publish on `release.published`, GitOps on `gitops.updated` (or is skipped on
`gitops.superseded`), Reconcile on the service's own Argo CD sync, Rollout on
the workload's pods running the release digest, Verify on 5 consecutive
public checks that serve the release's `X-Release-ID`. A stage with no evidence
before one that has started shows `unknown`.

A synced GitOps commit without a `Release-Id:` trailer was not made by CI,
so it becomes a config release (`<service>/config-<short-sha>/<environment>`)
with the GitOps commit, Reconcile, Rollout and Verify stages. See
[`docs/config-releases.md`](docs/config-releases.md).

Rollout evidence is attributed through Argo CD, not through pod annotations:
a release owns its workload's runtime events from the sync of its GitOps
commit until the Application's next sync. See
[`docs/runtime.md`](docs/runtime.md).

## Install on your cluster

[`charts/mybuilds`](charts/mybuilds/README.md) installs mybuilds with Helm
or as an Argo CD Application, from `oci://ghcr.io/spicyhek/charts/mybuilds`.
Its README covers the values and connecting your services: the ingest
Secret, GitHub webhooks, Argo CD Notifications, workload labels and the
release workflow actions ([`docs/actions.md`](docs/actions.md)).
`mybuilds doctor` then says which of those connections is missing
([`docs/doctor.md`](docs/doctor.md)).

## Run locally

Build the frontend once (Node 22), then run the server:

```bash
(cd web && npm ci && npm run build)
MYBUILDS_FIXTURES=true go run ./cmd/server
```

PowerShell:

```powershell
cd web; npm ci; npm run build; cd ..
$env:MYBUILDS_FIXTURES = 'true'; go run ./cmd/server
```

The UI and API are on <http://localhost:8080>, metrics on
<http://localhost:9090/metrics>. The database is created at `data/mybuilds.db`.
Without a frontend build the API still works and pages answer 404.

Fixture mode inserts two sample releases and then replays the recorded
`personal-site` release #11 through the real ingestion path, with its
timestamps shifted to now and the real gaps between deliveries (long waits
capped at 20 s), so the pipeline view moves live about five seconds after
startup. The replay is skipped when that release is already in the database;
delete the database file to see it again.

For frontend work, `npm run dev` in `web/` serves the app on
<http://localhost:5173> with hot reload and proxies `/api`, `/hooks` and the
health endpoints to the Go server on :8080.

## Configuration

| Variable | Default | Purpose |
| --- | --- | --- |
| `MYBUILDS_LISTEN` | `:8080` | Public listener: UI, read API, `/healthz`, `/readyz` |
| `MYBUILDS_METRICS_LISTEN` | `:9090` | Cluster-internal `/metrics` |
| `MYBUILDS_DB_PATH` | `data/mybuilds.db` | SQLite file; the directory is created |
| `MYBUILDS_FIXTURES` | `false` | Insert sample releases at startup |
| `MYBUILDS_LOG_LEVEL` | `info` | `debug`, `info`, `warn` or `error` |
| `RELEASE_ID` | `unknown` | This deployment's release ID, returned as `X-Release-ID` on `/healthz` |
| `MYBUILDS_GITHUB_WEBHOOK_SECRET` | unset | Enables `POST /hooks/github` |
| `MYBUILDS_CI_EVENT_SECRET` | unset | Enables `POST /api/v1/ci-events` |
| `MYBUILDS_ARGOCD_TOKEN` | unset | Enables `POST /hooks/argocd` |
| `MYBUILDS_RUNTIME_WATCH` | `auto` | `auto` watches Kubernetes when running in a cluster; `off` disables it |
| `MYBUILDS_VERIFIER` | `auto` | `auto` checks public URLs unless in fixture mode; `off` disables it |
| `MYBUILDS_GITHUB_TOKEN` | unset | Read-only token for following running jobs' steps; see [`docs/ingestion.md`](docs/ingestion.md#following-steps-of-running-jobs) |
| `MYBUILDS_JOB_POLLER` | `auto` | `auto` polls running jobs when the token is set and not in fixture mode; `off` disables it |
| `MYBUILDS_SERVICES_FILE` | unset | Service map JSON: the services to track. Unset, nothing is tracked (a warning is logged), except in fixture mode, which uses `internal/services/fixtures.json` |
| `MYBUILDS_LABEL_PREFIX` | `mybuilds.brendanmanley.com` | Domain of the `<prefix>/managed=true` label that selects watched workloads and of the `<prefix>/release-id` annotation; see [`docs/runtime.md`](docs/runtime.md) |

An ingestion endpoint whose secret is unset answers `503`. Secrets are never
logged.

Fixture mode is a runtime switch rather than a build flag so that one image
serves production, screenshots and the CI smoke test.

## Endpoints

| Method and path | Purpose |
| --- | --- |
| `GET /healthz` | Liveness. Returns `X-Release-ID` and `Cache-Control: no-store` |
| `GET /readyz` | Readiness. 503 when the database does not answer |
| `GET /api/v1/releases` | Newest releases first, with stages. Query: `limit` (1–200, default 50), `service`, `kind` (`application`, `config`), `outcome` (a release state; `skipped` includes superseded releases), `drill` (`true` keeps only drills, `false` hides them) and `cursor`. `next_cursor` continues the list and is null on the last page |
| `GET /api/v1/releases/{release_id}` | One release with each stage's steps. IDs contain slashes, e.g. `personal-site/ce61154/production/11` |
| `GET /api/v1/releases/{release_id}/timeline` | Every state the release passed through, projected from its events in order, for replay. See [`docs/replay.md`](docs/replay.md) |
| `GET /api/v1/releases/{release_id}/events` | Every normalized event the release's projection reads, in ID order, for recording it as a test fixture. See [`docs/replay.md`](docs/replay.md) |
| `GET /api/v1/stream` | Server-Sent Events: `hello`, then `release.created` and `release.updated` with the full release view. The SSE `id` is the event ID; a reconnect with `Last-Event-ID` replays what was missed, or sends `snapshot` when the cursor is too old |
| `GET /api/v1/meta` | Version (from `VERSION`), release ID, fixture mode and the public parts of the service map |
| `POST /hooks/github` | GitHub `workflow_run` and `workflow_job` webhooks |
| `POST /api/v1/ci-events` | CI-signed `release.published`, `gitops.updated`, `gitops.superseded` |
| `POST /hooks/argocd` | Argo CD Notifications |
| `GET /metrics` | Prometheus metrics, on the metrics listener only |
| `GET /doctor` | Which connections work and which is missing, as text or JSON (`?format=json`), on the metrics listener only. See [`docs/doctor.md`](docs/doctor.md) |
| `GET /*` | Frontend, with `index.html` fallback for client-side routes |

API responses are built from an explicit allowlist of fields; internal IDs
and raw provider payloads are never returned. The ingestion payloads,
signatures and status codes are in [docs/ingestion.md](docs/ingestion.md).
In production a Cloudflare Worker answers the three `POST` routes first and
queues each delivery for mybuilds to drain ([docs/buffer.md](docs/buffer.md)),
so a restart of the pod loses nothing.

## Container

```bash
docker build -t mybuilds .
docker run --rm -p 8080:8080 -p 9090:9090 -e MYBUILDS_FIXTURES=true mybuilds
```

The Dockerfile builds the frontend in a Node stage, so no local `npm run
build` is needed for the image. The image is `distroless/static`, runs as
`nonroot` (uid 65532) and keeps its database in `/data`. When a volume is mounted there, set `fsGroup: 65532` on
the pod. SQLite comes from the pure-Go `modernc.org/sqlite`, so the build has
`CGO_ENABLED=0` and cross-compiles for the cluster's arm64 nodes.

## Versioning

mybuilds follows [Semantic Versioning](https://semver.org/). The version is in
`VERSION`, embedded into the binary by `version.go`, so a local run, the
tests and the image report the same one: in `/api/v1/meta`, the UI header,
the `mybuilds_build_info` metric and the User-Agent of its own requests.
`CHANGELOG.md` lists what each version changed. Bump it in the PR that makes
the change:

- MAJOR when a caller that worked before would now fail: an event sender
  (GitHub, Argo CD, a CI workflow) or a reader of `/api/v1/*`.
- MINOR for a new feature, endpoint, field or tracked service, or a changed
  default that keeps callers working.
- PATCH for a bug fix.

Changes to CI, docs or tests alone need no bump. After the PR merges, tag its
merge commit and push the tag (tags do not start a release; images keep their
`sha-` tags):

```bash
git tag -a v1.11.0 <merge commit> -m "mybuilds 1.11.0"
git push origin v1.11.0
```

Other repositories use the actions in `actions/` as `@v1`
([docs/actions.md](docs/actions.md)). `v1` is a moving tag on the newest
1.x release; move it with the version tag once a release with an action
change has run its own workflow successfully:

```bash
git tag -f v1 v1.15.0
git push -f origin v1
```

## Tests

```bash
go test ./...
```

`internal/ingest` replays the real `personal-site` release #11 from recorded
deliveries: in live order, again as duplicates, and reversed and shuffled,
and checks that the release is the same each time.

`internal/releases` replays every recorded release in
`internal/releases/testdata/releases/` and checks it against a stored
snapshot of the release and its timeline. Recording one, and updating the
snapshots after an intended projector change, is described in
[docs/replay.md](docs/replay.md), "Recorded releases as fixtures".

CI (`.github/workflows/release.yml`) builds the frontend (which type-checks
it), then runs `gofmt`, `go vet` and the tests on every pull request. On `main` it also builds the image, runs a smoke test
against it, pushes `linux/amd64` and `linux/arm64` to
`ghcr.io/spicyhek/mybuilds` and records the digest.

The `bump-gitops` job then promotes that digest with the
[`bump-gitops` action](docs/actions.md), run from the commit being
released: it pins it in `homelab-infra/k8s/apps/mybuilds/kustomization.yml`,
rewrites `release-patch.yml` with the release ID, opens a pull request and
squash-merges it as `Deploy mybuilds sha-...` with a `Release-Id:` trailer,
and Argo CD syncs it. It needs the `INFRA_REPO_TOKEN` Actions secret, a
fine-grained token limited to `homelab-infra` with `contents: write` and
`pull-requests: write`. A run whose commit is no longer the head of `main`
skips the promotion and reports it as superseded. CI also runs
`actions/bump-gitops/test.sh`, the tests of the action's kustomization
edits.
