package doctor_test

import (
	"bytes"
	"context"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/spicyhek/mybuilds/internal/doctor"
	"github.com/spicyhek/mybuilds/internal/events"
	"github.com/spicyhek/mybuilds/internal/fixtures"
	"github.com/spicyhek/mybuilds/internal/ingest"
	"github.com/spicyhek/mybuilds/internal/ingest/verify"
	"github.com/spicyhek/mybuilds/internal/kube"
	"github.com/spicyhek/mybuilds/internal/releases"
	"github.com/spicyhek/mybuilds/internal/services"
	"github.com/spicyhek/mybuilds/internal/storage"
)

var (
	now     = time.Date(2026, 11, 8, 12, 0, 0, 0, time.UTC)
	secrets = ingest.Secrets{GitHubWebhook: "gh", CIEvents: "ci", ArgoCDToken: "argo"}
)

type env struct {
	store    *storage.Store
	svcs     services.Map
	ingester *ingest.Ingester
}

func newEnv(t *testing.T, s ingest.Secrets) *env {
	t.Helper()
	ctx := context.Background()
	store, err := storage.Open(ctx, filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	if _, err := store.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	svcs, err := services.Fixtures()
	if err != nil {
		t.Fatal(err)
	}
	in := ingest.New(ingest.Options{Store: store, Projector: releases.NewProjector(store, svcs, nil),
		Services: svcs, Secrets: s, Now: func() time.Time { return now.Add(-time.Hour) }})
	return &env{store: store, svcs: svcs, ingester: in}
}

// send delivers d signed with the given secrets.
func (e *env) send(t *testing.T, d fixtures.Delivery, s ingest.Secrets) {
	t.Helper()
	h := http.Header{}
	for k, v := range d.Headers {
		h.Set(k, v)
	}
	switch d.Provider {
	case events.ProviderGitHub:
		h.Set("X-Hub-Signature-256", verify.Sign(s.GitHubWebhook, d.Body))
	case events.ProviderCI:
		h.Set("X-Mybuilds-Signature-256", verify.Sign(s.CIEvents, d.Body))
	case events.ProviderArgoCD:
		h.Set("Authorization", "Bearer "+s.ArgoCDToken)
	}
	e.ingester.Ingest(context.Background(), d.Provider, h, d.Body)
}

func deliveries(t *testing.T) []fixtures.Delivery {
	t.Helper()
	ds, err := fixtures.Deliveries("personal-site-11")
	if err != nil {
		t.Fatal(err)
	}
	return ds
}

type fakeWatch struct {
	status      kube.WatchStatus
	deployments map[string]kube.DeploymentInfo
}

func (f fakeWatch) Status() kube.WatchStatus { return f.status }
func (f fakeWatch) Deployment(ns, name string) kube.DeploymentInfo {
	return f.deployments[ns+"/"+name]
}

type fakeProber struct{ res events.VerifyCheck }

func (f fakeProber) Check(_ context.Context, v services.Verify, _ string, _ time.Time) events.VerifyCheck {
	r := f.res
	r.Endpoint = v.URL
	return r
}

func (e *env) options(w doctor.Watch, p doctor.Prober) doctor.Options {
	return doctor.Options{Version: "1.17.0", ReleaseID: "mybuilds/abc1234/production/9", LabelPrefix: "mybuilds.example.org",
		Services: e.svcs, Store: e.store, Ingest: e.ingester.Status, Watch: w, Verifier: true, Prober: p,
		Now: func() time.Time { return now }}
}

func find(t *testing.T, r doctor.Report, section, name string) doctor.Check {
	t.Helper()
	for _, s := range r.Sections {
		if s.Title != section {
			continue
		}
		for _, c := range s.Checks {
			if c.Name == name {
				return c
			}
		}
	}
	t.Fatalf("no check %q in %q", name, section)
	return doctor.Check{}
}

func expect(t *testing.T, r doctor.Report, section, name string, status doctor.Status, detail string) {
	t.Helper()
	c := find(t, r, section, name)
	if c.Status != status || !strings.Contains(c.Detail, detail) {
		t.Errorf("%s / %s = %s %q, want %s containing %q", section, name, c.Status, c.Detail, status, detail)
	}
	if c.Status != doctor.OK && c.Status != doctor.Skip && c.Hint == "" && name != "Latest release" {
		t.Errorf("%s / %s: %s without a hint", section, name, c.Status)
	}
}

const site = "personal-site (production)"

func TestConnectedService(t *testing.T) {
	e := newEnv(t, secrets)
	for _, d := range deliveries(t) {
		e.send(t, d, secrets)
	}
	svc, _ := e.svcs.ByName("personal-site")
	watch := fakeWatch{
		status: kube.WatchStatus{Started: true, Selector: "mybuilds.example.org/managed=true", SyncedAt: &now,
			Namespaces: []kube.NamespaceStatus{{Namespace: svc.Workload.Namespace, Synced: true}}},
		deployments: map[string]kube.DeploymentInfo{svc.WorkloadKey(): {Found: true, ReleaseID: "personal-site/ce61154/production/11"}},
	}
	prober := fakeProber{events.VerifyCheck{StatusCode: 200, LatencyMS: 80, ObservedReleaseID: "personal-site/ce61154/production/11"}}
	r := doctor.Run(context.Background(), e.options(watch, prober))

	for _, name := range []string{"GitHub webhooks", "CI events", "Argo CD notifications"} {
		expect(t, r, "Server", name, doctor.OK, "accepted since start")
	}
	expect(t, r, "Server", "Service map", doctor.OK, "services")
	expect(t, r, "Server", "Runtime watch", doctor.OK, "watching")
	expect(t, r, site, "Workflow runs", doctor.OK, "received, last 1h ago")
	expect(t, r, site, "Workflow jobs", doctor.OK, "received")
	expect(t, r, site, "Release report", doctor.OK, "1 received")
	expect(t, r, site, "GitOps report", doctor.OK, "1 received")
	expect(t, r, site, "Argo CD sync", doctor.OK, "received")
	expect(t, r, site, "Workload", doctor.OK, "runs personal-site/ce61154/production/11")
	expect(t, r, site, "Public check", doctor.OK, "HTTP 200 in 80 ms")
	expect(t, r, site, "Latest release", doctor.OK, "personal-site/ce61154/production/11")
}

func TestMissingConnections(t *testing.T) {
	e := newEnv(t, ingest.Secrets{GitHubWebhook: secrets.GitHubWebhook, CIEvents: secrets.CIEvents})
	ds := deliveries(t)
	// A run of a workflow the map does not name, and CI events signed with
	// the wrong secret.
	other := ds[0]
	other.Headers = map[string]string{"X-GitHub-Event": "workflow_run", "X-GitHub-Delivery": "other-1"}
	other.Body = bytes.Replace(ds[0].Body, []byte(`.github/workflows/release.yml`), []byte(`.github/workflows/deploy.yml`), 1)
	e.send(t, other, secrets)
	for _, d := range ds {
		if d.Provider == events.ProviderCI {
			e.send(t, d, ingest.Secrets{CIEvents: "stale"})
		}
	}

	svc, _ := e.svcs.ByName("personal-site")
	watch := fakeWatch{status: kube.WatchStatus{Started: true, Namespaces: []kube.NamespaceStatus{
		{Namespace: svc.Workload.Namespace, Error: `deployments: deployments.apps is forbidden`},
	}}}
	prober := fakeProber{events.VerifyCheck{StatusCode: 200, LatencyMS: 80}}
	r := doctor.Run(context.Background(), e.options(watch, prober))

	expect(t, r, "Server", "CI events", doctor.Fail, "rejected (401")
	expect(t, r, "Server", "Argo CD notifications", doctor.Warn, "not configured")
	expect(t, r, "Server", "Runtime watch", doctor.Fail, "forbidden")
	expect(t, r, site, "Workflow runs", doctor.Warn, "deploy.yml")
	expect(t, r, site, "Workflow jobs", doctor.Skip, "waiting")
	expect(t, r, site, "Argo CD sync", doctor.Skip, "not configured")
	expect(t, r, site, "Workload", doctor.Skip, "cannot list")
	expect(t, r, site, "Public check", doctor.Warn, "without an X-Release-ID header")
	expect(t, r, site, "Latest release", doctor.Warn, "none yet")
	if r.Failures == 0 || r.Warnings == 0 {
		t.Errorf("report counts %d failures, %d warnings", r.Failures, r.Warnings)
	}
}

func TestUnlabeledWorkloadAndDownCheck(t *testing.T) {
	e := newEnv(t, secrets)
	svc, _ := e.svcs.ByName("personal-site")
	watch := fakeWatch{status: kube.WatchStatus{Started: true, Namespaces: []kube.NamespaceStatus{
		{Namespace: svc.Workload.Namespace, Synced: true},
	}}}
	prober := fakeProber{events.VerifyCheck{Result: events.CheckFail, Reason: "Connection failed"}}
	r := doctor.Run(context.Background(), e.options(watch, prober))
	expect(t, r, site, "Workload", doctor.Fail, "mybuilds.example.org/managed=true")
	expect(t, r, site, "Public check", doctor.Fail, "Connection failed")
	expect(t, r, site, "Workflow runs", doctor.Warn, "none received")

	watch.deployments = map[string]kube.DeploymentInfo{svc.WorkloadKey(): {Found: true}}
	r = doctor.Run(context.Background(), e.options(watch, prober))
	expect(t, r, site, "Workload", doctor.Warn, "no mybuilds.example.org/release-id")
}

func TestEmptyServiceMapAndWatchOff(t *testing.T) {
	e := newEnv(t, secrets)
	o := e.options(nil, nil)
	o.Services, _ = services.Load("")
	o.WatchOff = "not running in a cluster"
	r := doctor.Run(context.Background(), o)
	expect(t, r, "Server", "Service map", doctor.Fail, "empty")
	expect(t, r, "Server", "Runtime watch", doctor.Skip, "not running in a cluster")
	if len(r.Sections) != 1 {
		t.Errorf("%d sections, want only Server", len(r.Sections))
	}

	var b strings.Builder
	if err := doctor.Render(&b, r); err != nil {
		t.Fatal(err)
	}
	out := b.String()
	for _, want := range []string{
		"mybuilds 1.17.0 (mybuilds/abc1234/production/9), checked 2026-11-08 12:00 UTC",
		"  FAIL  Service map ",
		"→ List your services under services:",
		"1 failure\n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("rendered report lacks %q:\n%s", want, out)
		}
	}
}
