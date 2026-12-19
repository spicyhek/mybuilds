# GitHub Actions for tracked repositories

A release workflow reports to mybuilds and promotes its image with two
composite actions from this repository:

| Action | Does |
| --- | --- |
| [`actions/report`](../actions/report/action.yml) | Sends one signed CI event: `release.published`, `gitops.updated` or `gitops.superseded` ([`ingestion.md`](ingestion.md#ci-signed-events)). Never fails the release unless `fail-on-error: true`. |
| [`actions/bump-gitops`](../actions/bump-gitops/action.yml) | Pins the image digest in a kustomization in the GitOps repository, writes the release-ID patch the runtime watch reads, and commits with a `Release-Id:` trailer: pushed to the branch, or through a pull request it squash-merges. Skips a release whose branch has moved on. |

Reference them as `spicyhek/mybuilds/actions/report@v1` and
`spicyhek/mybuilds/actions/bump-gitops@v1`. `v1` follows mybuilds' major
version, which changes only when an event sender would break (README,
"Versioning"). mybuilds' own `release.yml` runs them from the commit being
released, so every mybuilds release tests them before the tag moves.

## What the setup assumes

- **GitHub Actions on an Ubuntu runner.** The actions need `bash`, `jq`,
  `openssl`, `curl`, `git` and `gh`, which GitHub's hosted runners have.
- **A Kustomize directory per service** in the GitOps repository, with an
  `images` entry for the image (`name: ghcr.io/owner/app`). The first
  promotion adds `release-patch.yml` to its `patches`.
- **A Deployment** labeled `<prefix>/managed: "true"`, on the Deployment and
  its pod template, where `<prefix>` is the instance's
  `MYBUILDS_LABEL_PREFIX` ([`runtime.md`](runtime.md)).
- **An app that answers its health check with `X-Release-ID`**, read from
  the environment variable `bump-gitops` sets with `container`, for the
  Verify stage ([`verification.md`](verification.md)).
- **An entry in the instance's service map** whose `workflow`, `branch` and
  `jobs` match the workflow (README, "Configuration").

## Secrets

| Secret | Used by | Value |
| --- | --- | --- |
| `MYBUILDS_CI_EVENT_SECRET` | `report` | The instance's `MYBUILDS_CI_EVENT_SECRET`. Without it the events are skipped with a warning. |
| A GitOps token, such as `GITOPS_TOKEN` | `bump-gitops` | A fine-grained token limited to the GitOps repository with **Contents: write**, plus **Pull requests: write** in `pull-request` mode. |

The job running `bump-gitops` needs `contents: read` on its own repository
for the superseded check, which uses the job's `GITHUB_TOKEN`.

## A release workflow

```yaml
name: Release
on:
  push:
    branches: [main]

env:
  IMAGE_NAME: ghcr.io/owner/web
  MYBUILDS_URL: https://mybuilds.example.org

jobs:
  # The service map maps these job names to stages:
  #   "build": { "stage": "build", "from_step": [{ "step": "Push image", "stage": "publish" }] },
  #   "bump-gitops": { "stage": "gitops" }
  build:
    runs-on: ubuntu-latest
    permissions:
      contents: read
      packages: write
    outputs:
      release_id: ${{ steps.release.outputs.id }}
      digest: ${{ steps.push.outputs.digest }}
    steps:
      - uses: actions/checkout@v7
      # <service>/<short sha>/<environment>/<run number>; mybuilds rejects any other shape.
      - name: Set release ID
        id: release
        run: echo "id=web/${GITHUB_SHA::7}/production/${GITHUB_RUN_NUMBER}" >> "$GITHUB_OUTPUT"
      - uses: docker/login-action@v4
        with:
          registry: ghcr.io
          username: ${{ github.actor }}
          password: ${{ secrets.GITHUB_TOKEN }}
      - name: Push image
        id: push
        uses: docker/build-push-action@v7
        with:
          push: true
          tags: ${{ env.IMAGE_NAME }}:sha-${{ github.sha }}
      - name: Report release to mybuilds
        uses: spicyhek/mybuilds/actions/report@v1
        with:
          url: ${{ env.MYBUILDS_URL }}
          secret: ${{ secrets.MYBUILDS_CI_EVENT_SECRET }}
          type: release.published
          release-id: ${{ steps.release.outputs.id }}
          artifact: ${{ env.IMAGE_NAME }}
          artifact-digest: ${{ steps.push.outputs.digest }}

  bump-gitops:
    needs: build
    runs-on: ubuntu-latest
    permissions:
      contents: read
    steps:
      - name: Promote
        id: bump
        uses: spicyhek/mybuilds/actions/bump-gitops@v1
        with:
          repository: owner/gitops
          path: apps/web
          token: ${{ secrets.GITOPS_TOKEN }}
          image: ${{ env.IMAGE_NAME }}
          digest: ${{ needs.build.outputs.digest }}
          release-id: ${{ needs.build.outputs.release_id }}
          deployment: web
          container: web
          mode: push
      # gitops.updated after the commit lands, gitops.superseded when main
      # moved on, nothing when the GitOps repository already ran this digest.
      - name: Report GitOps outcome to mybuilds
        uses: spicyhek/mybuilds/actions/report@v1
        with:
          url: ${{ env.MYBUILDS_URL }}
          secret: ${{ secrets.MYBUILDS_CI_EVENT_SECRET }}
          type: ${{ steps.bump.outputs.event }}
          release-id: ${{ needs.build.outputs.release_id }}
          gitops-repository: ${{ steps.bump.outputs.gitops-repository }}
          gitops-sha: ${{ steps.bump.outputs.gitops-sha }}
          superseded-by: ${{ steps.bump.outputs.superseded-by }}
```

Every input is described in the actions' `action.yml` files. The ones you
are most likely to change:

| `bump-gitops` input | Default | Meaning |
| --- | --- | --- |
| `mode` | `pull-request` | `push` commits straight to `branch`; `pull-request` opens a pull request and squash-merges it, for a branch that requires one. |
| `branch` | `main` | The branch Argo CD syncs. |
| `namespace` | `default` | The Deployment's namespace. |
| `container` | none | The container that gets the release ID in `release-id-env` (`RELEASE_ID`). |
| `label-prefix` | `mybuilds.brendanmanley.com` | Must match the instance's `MYBUILDS_LABEL_PREFIX`, which is `labelPrefix` in the Helm chart (default `mybuilds`). |
| `subject` | `Deploy <service> sha-<sha>` | The GitOps commit's subject; in `pull-request` mode the squash commit adds ` (#<number>)`. |
| `before-commit` | none | Bash run in the GitOps checkout before the commit. |

## GitOps directory in the service's own repository

The GitOps directory can live in the service's repository, such as
`deploy/`, instead of a separate GitOps repository:

```yaml
  bump-gitops:
    needs: build
    runs-on: ubuntu-latest
    permissions:
      contents: write
    steps:
      - name: Promote
        id: bump
        uses: spicyhek/mybuilds/actions/bump-gitops@v1
        with:
          repository: ${{ github.repository }}
          path: deploy
          token: ${{ secrets.GITHUB_TOKEN }}
          # ...the other inputs as above
```

The job's `GITHUB_TOKEN` pushes the bump, so no other token is needed, and
a push made with it starts no workflow, so the bump does not release again.
The bump lands on `main` after the commit it releases: pull before pushing
the next commit, or the push is rejected.

## Other files in the same commit

`before-commit` runs in the root of the GitOps checkout after the digest is
pinned, with the job's environment plus `DIGEST`, `RELEASE_ID`, `IMAGE` and
`GITOPS_PATH`. Whatever it changes is committed with the release. mynids
moves a second workload onto the same image this way:

```yaml
          before-commit: |
            sed -i "s|newTag: .*|newTag: sha-${GITHUB_SHA}|" k8s/daemonsets/zeek/kustomization.yml
```

## Testing

`bash actions/bump-gitops/test.sh` tests the kustomization edits; CI runs
it on every pull request. The edits use POSIX `awk` and keep comments and
formatting, so a promotion's diff is the digest line and the release patch.
