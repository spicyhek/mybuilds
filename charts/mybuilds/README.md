# mybuilds Helm chart

Installs mybuilds on a Kubernetes cluster that deploys with Argo CD from a
GitOps repository. mybuilds then follows each release of your services from
commit to image to GitOps commit to running pods to a verified public
response.

The chart installs mybuilds itself. Four things connect your services to it,
and they live outside the chart: the ingest Secret, a GitHub webhook per
repository, Argo CD Notifications, and the two actions in each release
workflow ([Connect your services](#connect-your-services)).

## Requirements

- Kubernetes 1.29 or later.
- Argo CD, syncing from a GitOps repository with a Kustomize directory per
  service.
- GitHub Actions release workflows that push an image and bump the GitOps
  repository.
- A public HTTPS route to mybuilds: GitHub and your workflows send it
  events. Argo CD can use the public URL or the in-cluster Service.
- A volume for the SQLite database (1 Gi by default).

## Install with Argo CD

The chart is published to GHCR as an OCI artifact. Create the namespace and
the ingest Secret first ([step 1](#1-the-ingest-secret)), so mybuilds starts
with them. Then one Application installs the chart:

```yaml
apiVersion: argoproj.io/v1alpha1
kind: Application
metadata:
  name: mybuilds
  namespace: argocd
spec:
  project: default
  destination:
    server: https://kubernetes.default.svc
    namespace: mybuilds
  source:
    repoURL: ghcr.io/spicyhek/charts
    chart: mybuilds
    targetRevision: 0.2.2
    helm:
      valuesObject:
        labelPrefix: mybuilds.example.org
        ingress:
          enabled: true
          className: nginx
          host: mybuilds.example.org
          tls: [{ secretName: mybuilds-tls, hosts: [mybuilds.example.org] }]
        services:
          - name: web
            environment: production
            repository: example/web
            workflow: .github/workflows/release.yml
            branch: main
            argocd_application: web
            jobs:
              build: { stage: build, from_step: [{ step: Push image, stage: publish }] }
              bump-gitops: { stage: gitops }
            workload: { namespace: web, deployment: web }
            verify: { url: https://web.example.org/healthz }
  syncPolicy:
    automated: { prune: true, selfHeal: true }
    syncOptions: [CreateNamespace=true]
```

Argo CD needs the registry declared once as a Helm OCI repository:

```yaml
apiVersion: v1
kind: Secret
metadata:
  name: ghcr-charts
  namespace: argocd
  labels:
    argocd.argoproj.io/secret-type: repository
stringData:
  type: helm
  url: ghcr.io/spicyhek/charts
  enableOCI: "true"
```

Without Argo CD:

```bash
helm install mybuilds oci://ghcr.io/spicyhek/charts/mybuilds --version 0.2.2 \
  --namespace mybuilds --create-namespace --values my-values.yaml
```

## Values

`values.yaml` documents every value, and `values.schema.json` rejects
unknown keys and wrong types at install. The main groups:

| Value | Default | Meaning |
| --- | --- | --- |
| `services` | `[]` | The service map: each service's repository, release workflow, job-to-stage mapping, Argo CD Application, workload and public check. The format is mybuilds' `MYBUILDS_SERVICES_FILE`. Empty, mybuilds tracks nothing. |
| `existingServicesConfigMap` | none | A ConfigMap you manage, with the map under `services.json`, instead of `services`. |
| `labelPrefix` | `mybuilds` | Domain of the `<prefix>/managed=true` label on watched workloads and the `<prefix>/release-id` annotation. Use a domain you control. |
| `ingestSecret` | `<release>-ingest` | The Secret with the ingestion secrets ([below](#1-the-ingest-secret)). The chart never creates it. |
| `ingress.*` | off | An Ingress for the UI, API and ingestion endpoints. `/metrics` stays on its own port. |
| `persistence.*` | on, 1 Gi | The database volume. The claim survives `helm uninstall`. |
| `runtimeWatch.enabled` | `true` | A read-only Role in each workload namespace, for the Rollout stage. |
| `verifier.enabled` | `true` | Public checks of each service's `verify.url`, for the Verify stage. |
| `litestream.*` | off | Replicates the database to object storage and restores it into an empty volume. |
| `sqs.*` | off | The off-cluster ingestion buffer's consumer (mybuilds `docs/buffer.md`). |
| `image.tag`, `image.digest` | `appVersion` | The mybuilds image. A digest pins it. |

A changed service map restarts the pod, which reads the map at startup.

## Connect your services

### 1. The ingest Secret

mybuilds checks every event it receives. Create the Secret in mybuilds'
namespace, before installing, with any of these keys; an endpoint whose key
is missing answers `503`:

```bash
kubectl create namespace mybuilds
kubectl -n mybuilds create secret generic mybuilds-ingest \
  --from-literal=MYBUILDS_GITHUB_WEBHOOK_SECRET="$(openssl rand -hex 32)" \
  --from-literal=MYBUILDS_CI_EVENT_SECRET="$(openssl rand -hex 32)" \
  --from-literal=MYBUILDS_ARGOCD_TOKEN="$(openssl rand -hex 32)"
```

`MYBUILDS_GITHUB_TOKEN` is optional: a fine-grained token with
**Actions: Read-only** on the tracked repositories lets mybuilds follow a
running job's steps instead of seeing only its start and end.

The pod reads the Secret at startup, so restart it after changing the
Secret: `kubectl -n mybuilds rollout restart deployment/mybuilds`.

### 2. A GitHub webhook per repository

In each tracked repository: **Settings > Webhooks > Add webhook**, payload
URL `https://<your mybuilds>/hooks/github`, content type
`application/json`, the `MYBUILDS_GITHUB_WEBHOOK_SECRET` value as the
secret, and only the **Workflow runs** and **Workflow jobs** events.

### 3. Argo CD Notifications

Merge [`extras/argocd-notifications-cm.yaml`](extras/argocd-notifications-cm.yaml)
into your `argocd-notifications-cm`, add `mybuilds-argocd-token` to
`argocd-notifications-secret` (the `MYBUILDS_ARGOCD_TOKEN` value), and
subscribe each tracked Application:

```yaml
metadata:
  annotations:
    notifications.argoproj.io/subscribe.mybuilds-on-sync-running.mybuilds: ""
    notifications.argoproj.io/subscribe.mybuilds-on-sync-succeeded.mybuilds: ""
    notifications.argoproj.io/subscribe.mybuilds-on-sync-failed.mybuilds: ""
    notifications.argoproj.io/subscribe.mybuilds-on-health-degraded.mybuilds: ""
```

The chart does not install this: Argo CD keeps every notification setting
in that one ConfigMap, and a chart that owned it would remove everyone
else's.

### 4. Label each workload

The runtime watch reads only objects labeled `<labelPrefix>/managed: "true"`.
Put the label on each tracked Deployment and on its pod template.

### 5. Release workflows

Each release workflow reports to mybuilds and promotes its image with
`spicyhek/mybuilds/actions/report@v1` and `bump-gitops@v1`. Pass the
chart's `labelPrefix` to `bump-gitops` as `label-prefix`: the action's
default is not the chart's. Setup, secrets and a full workflow:
[`docs/actions.md`](../../docs/actions.md).

Each service's health check must answer with an `X-Release-ID` header,
read from the environment variable `bump-gitops` sets, for the Verify stage.

## Check it

Ask mybuilds which connections work:

```bash
kubectl -n mybuilds exec deploy/mybuilds -c mybuilds -- /mybuilds doctor
```

It checks the ingest Secret, each repository's webhook deliveries, the
workflow reports, Argo CD notifications, the runtime watch's access and
labels, and each service's health check, and says what to change for each
one that is missing ([`docs/doctor.md`](../../docs/doctor.md)).

Then push a commit to a tracked repository. Its release appears at once
and moves through Source, Build, Publish, GitOps, Reconcile, Rollout and
Verify. A stage that stays `unknown` points at its connection:

| Stage stays unknown | Look at |
| --- | --- |
| Source, Build | The GitHub webhook's recent deliveries, and the service map's `repository`, `workflow`, `branch` and `jobs`. |
| Publish, GitOps | The workflow's "Report ... to mybuilds" steps' warnings. |
| Reconcile | The Application's subscriptions and `argocd_application`. |
| Rollout | The workload's label and `workload`; `mybuilds_runtime_watch_synced` on the metrics port. |
| Verify | The service's `X-Release-ID` header and `verify.url`. |

## Chart versions

`version` in `Chart.yaml` is the chart's own and changes with every chart
change. `appVersion` is the mybuilds version it runs by default, an image
tag. CI publishes each new chart version to
`oci://ghcr.io/spicyhek/charts/mybuilds` once its image is pushed.
