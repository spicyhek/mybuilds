# Changelog

mybuilds follows [Semantic Versioning](https://semver.org/); README.md (Versioning) says when to bump which part.
1.11.0 is the first version mybuilds reports. The versions before it were assigned afterwards, by applying the same
rules to the merged pull requests in order, and are not tagged. Until 1.11.0 the build reported its image tag
(`sha-...`) as its version.

## 1.17.2 (unreleased)

- An application release whose GitOps commit Argo CD never synced, because a later bump's commit synced first, now
  ends instead of waiting at Reconcile forever. Once a later release of the same service, whose `gitops.updated` came
  after its own, has a sync of its own commit, and the release was not adopted by a newer commit (deployed together),
  Reconcile, Rollout and Verify are skipped ("Never synced: `<sha>` synced after it") and the release ends as skipped,
  like a superseded one. Releases are re-projected at startup, so this also closes out such releases in history
  ([docs/config-releases.md](docs/config-releases.md)). Chart 0.2.2.

## 1.17.1 (2026-12-18)

Fixes found by installing mybuilds on a fresh cluster from the chart README alone.

- `bump-gitops` lists `release-patch.yml` with a `target` (the Deployment's kind and name), and adds one to an entry
  written without it. Before, a kustomization with a top-level `namespace:` whose resources omit it failed to build:
  kustomize matched the patch's own namespace before applying the kustomization's. It also runs `actions/checkout@v7`,
  as `@v4` ran on the deprecated Node 20.
- Rollout no longer fails at once with "Progress deadline exceeded" when the previous rollout had passed its deadline:
  the condition counts only once the Deployment's status reflects the new spec.
- The chart README creates the namespace and ingest Secret before installing, shows the OCI repository Secret, and
  pins the current chart version, which CI now checks. `docs/actions.md` covers a GitOps directory in the service's own
  repository and uses the current action versions. Chart 0.2.1.

## 1.17.0 (2026-12-18)

- `mybuilds doctor` ([docs/doctor.md](docs/doctor.md)) checks each connection a release depends on and says which one is
  missing and what to change: the ingestion secrets and senders rejected for a wrong one, each repository's webhook
  (runs and jobs), the release workflow's reports, Argo CD notifications and whether they match releases, the runtime
  watch's access to each namespace and each workload's label and release-ID annotation, and each service's health
  check, requested once. The server serves the report at `GET /doctor` on the metrics listener only; the subcommand
  prints it and exits 1 when a check fails. The chart's install notes point to it (chart 0.2.0).

## 1.16.0 (2026-12-17)

- A Helm chart, `charts/mybuilds` ([README](charts/mybuilds/README.md)), published to
  `oci://ghcr.io/spicyhek/charts/mybuilds`, installs mybuilds with Helm or as an Argo CD Application. The service map,
  label prefix, ingress, persistence, runtime watch, verifier, Litestream and the SQS consumer are values; a schema
  rejects unknown keys and wrong types. `extras/argocd-notifications-cm.yaml` holds the Argo CD Notifications settings
  to merge into a cluster's own. CI lints and renders the chart with every test values file, checks the manifests
  against the Kubernetes 1.29 schemas, and publishes each new chart version.
- Images are also tagged with their version (`ghcr.io/spicyhek/mybuilds:1.16.0`), the chart's default image.

## 1.15.0 (2026-12-16)

- Two GitHub Actions for tracked repositories, `actions/report` and `actions/bump-gitops`
  ([docs/actions.md](docs/actions.md)). `report` builds, signs and sends a `release.published`, `gitops.updated` or
  `gitops.superseded` event and never fails the release by default. `bump-gitops` pins the image digest in a
  kustomization, writes the release-ID patch, and commits with a `Release-Id:` trailer, pushed or through a squash-merged
  pull request, skipping a superseded release; `before-commit` adds other files to the same commit. Other repositories
  use them as `spicyhek/mybuilds/actions/...@v1`.
- mybuilds' own release workflow uses both actions instead of its inline steps, so each release tests them.
- The release list shows each pipeline as a thin segmented bar with a caption, instead of a row of squares. The caption
  names the stage that is running, awaited, failed, degraded or unknown, and otherwise counts the stages, with skipped
  ones counted apart from passed ones.

## 1.14.0 (2026-12-04)

- The image no longer has a built-in service map. A deployment names its map with `MYBUILDS_SERVICES_FILE`; without
  one, mybuilds logs a warning at startup and tracks nothing. Fixture mode without a map file uses the fixtures' own
  map, `internal/services/fixtures.json`, as do the tests.
- `MYBUILDS_LABEL_PREFIX` sets the domain of the `<prefix>/managed=true` label that selects watched workloads and of
  the `<prefix>/release-id` annotation. It defaults to `mybuilds.brendanmanley.com`, so existing manifests keep
  working; an invalid prefix stops startup.

## 1.13.0 (2026-11-29)

- Application releases show their source commit's subject line and author, from the GitHub `workflow_run` webhook's
  `head_commit`, the way config releases show their GitOps commit: in the release list, the details sidebar and the
  Source stage. `/api/v1/releases` gains `source_subject` and `source_author`. Releases whose runs were stored before
  this change keep showing their release ID.
- A pull request's merge commit shows the pull request's title, as "Title (#18)", instead of "Merge pull request #18
  from owner/branch", for application and config releases alike.

## 1.12.0 (2026-11-28)

- While a rollout restarts the pod, page loads get a "mybuilds is updating" page from the Worker that reloads once
  mybuilds is back, instead of Cloudflare's error page. The Worker gains routes for `/`, `/history*` and
  `/releases/*`.
- Fix the live event stream staying disconnected after a rollout: when the browser gives up on the stream, the UI
  opens a new one with backoff.

## 1.11.1 (2026-11-28)

- Remove failure drills from the UI: the Drills checkboxes, the DRILL tag and the drill scenario text. The `drill`
  field stays in the CI event contract and `/api/v1/releases` so no caller breaks.

## 1.11.0 (2026-11-22)

- mybuilds reports a semantic version from `VERSION` in `/api/v1/meta`, the `mybuilds_build_info` metric, its
  User-Agent and the UI header, instead of the image tag.

## 1.10.1 (2026-11-22)

- Fix the Build and Publish stages' in-progress state, and animate GitOps and Reconcile while they wait.
  ([#16](https://github.com/spicyhek/mybuilds/pull/16))

## 1.10.0 (2026-11-19)

- The Verify stage tolerates a single failed check, and the GitHub jobs API is polled for more accurate job timing.
  ([#15](https://github.com/spicyhek/mybuilds/pull/15))

## 1.9.1 (2026-11-18)

- Fix rollout tracking for mynids releases that deploy by image tag. ([#14](https://github.com/spicyhek/mybuilds/pull/14))

## 1.9.0 (2026-11-18)

- Track mynids releases. ([#13](https://github.com/spicyhek/mybuilds/pull/13))

## 1.8.1 (2026-11-17)

- Fix releases marked unknown when ReplicaSet snapshots were missing.
  ([#12](https://github.com/spicyhek/mybuilds/pull/12))

## 1.8.0 (2026-11-17)

- Recorded events: each release's normalized events, in order, for replaying it as a test fixture.
  ([#11](https://github.com/spicyhek/mybuilds/pull/11))

## 1.7.1 (2026-11-17)

- Fix a reverted mybuilds config release stuck with its rollout running.
  ([#10](https://github.com/spicyhek/mybuilds/pull/10))

## 1.7.0 (2026-11-17)

- An off-cluster ingestion buffer (Cloudflare Worker and queue) and tracking of mybuilds' own releases. Direct
  delivery to mybuilds keeps working. ([#9](https://github.com/spicyhek/mybuilds/pull/9))

## 1.6.2 (2026-11-16)

- Fix the default replay behavior. ([#8](https://github.com/spicyhek/mybuilds/pull/8))

## 1.6.1 (2026-11-16)

- Replay starts only when a release is clicked, and long text wraps.
  ([#7](https://github.com/spicyhek/mybuilds/pull/7))

## 1.6.0 (2026-11-16)

- Replay past releases, with a timeline endpoint. ([#6](https://github.com/spicyhek/mybuilds/pull/6))

## 1.5.0 (2026-11-14)

- Release history screen, with a shareable URL for every release. ([#5](https://github.com/spicyhek/mybuilds/pull/5))

## 1.4.0 (2026-11-14)

- Releases deployed together, and hand edits flagged. ([#4](https://github.com/spicyhek/mybuilds/pull/4))

## 1.3.0 (2026-11-13)

- Track config releases from homelab-infra. ([#3](https://github.com/spicyhek/mybuilds/pull/3))

## 1.2.0 (2026-11-13)

- The Verify stage. ([#2](https://github.com/spicyhek/mybuilds/pull/2))

## 1.1.0 (2026-11-12)

- Kubernetes rollout tracking, and a runtime watch for stored events.
  ([#1](https://github.com/spicyhek/mybuilds/pull/1))

## 1.0.0 (2026-11-11)

- The first deployed version: signed ingestion from GitHub webhooks, CI events and Argo CD notifications, release
  projection, the API, Server-Sent Events and the UI. The ingestion contract in docs/ingestion.md has only gained
  fields since, so no later change needed a major bump.
