package releases_test

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/spicyhek/mybuilds/internal/events"
	"github.com/spicyhek/mybuilds/internal/releases"
	"github.com/spicyhek/mybuilds/internal/services"
	"github.com/spicyhek/mybuilds/internal/storage"
)

// skipHarness stores events and projects each one on arrival, as ingestion
// and the runtime watch do.
type skipHarness struct {
	t         *testing.T
	ctx       context.Context
	store     *storage.Store
	projector *releases.Projector
	n         int
}

var skipT0 = time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)

func skipAt(s int) time.Time { return skipT0.Add(time.Duration(s) * time.Second) }

func newSkipHarness(t *testing.T) *skipHarness {
	t.Helper()
	ctx := context.Background()
	store := openStore(t, ctx)
	svcs, err := services.Fixtures()
	if err != nil {
		t.Fatal(err)
	}
	return &skipHarness{t: t, ctx: ctx, store: store, projector: releases.NewProjector(store, svcs, nil)}
}

func openStore(t *testing.T, ctx context.Context) *storage.Store {
	t.Helper()
	store, err := storage.Open(ctx, filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	if _, err := store.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	return store
}

func (h *skipHarness) add(provider, typ string, s int, keys events.Keys, payload any) {
	h.t.Helper()
	data, err := json.Marshal(payload)
	if err != nil {
		h.t.Fatal(err)
	}
	h.n++
	ev := &events.Event{Provider: provider, DeliveryID: fmt.Sprintf("%s/%d", typ, h.n), Type: typ, Attempt: 1,
		OccurredAt: skipAt(s), ReceivedAt: skipAt(s), Keys: keys, Payload: data}
	if _, err := h.store.InsertEvent(h.ctx, ev); err != nil {
		h.t.Fatal(err)
	}
	if _, err := h.projector.ProjectEvent(h.ctx, *ev); err != nil {
		h.t.Fatal(err)
	}
}

// release records an application release through gitops.updated, at s+5.
func (h *skipHarness) release(run int, gitops string, s int) string {
	sha := strings.Repeat(string(rune('a'+run%6)), 40)
	id := fmt.Sprintf("personal-site/%s/production/%d", sha[:7], run)
	keys := events.Keys{ReleaseID: id, RunID: int64(run)}
	h.add(events.ProviderCI, events.TypeReleasePublished, s, keys, events.ReleasePublished{
		ReleaseID: id, Service: "personal-site", Environment: "production", SourceSHA: sha,
		Artifact: "ghcr.io/spicyhek/homelab-hosted-personal-site", ArtifactDigest: "sha256:" + strings.Repeat("d", 64),
		WorkflowRunID: int64(run), WorkflowRunNumber: run, RunAttempt: 1, OccurredAt: skipAt(s)})
	keys.Revision = gitops
	h.add(events.ProviderCI, events.TypeGitOpsUpdated, s+5, keys, events.GitOpsUpdated{
		ReleaseID: id, GitOpsRepository: "spicyhek/homelab-infra", GitOpsSHA: gitops, WorkflowRunID: int64(run),
		RunAttempt: 1, OccurredAt: skipAt(s + 5)})
	return id
}

// sync records Argo CD syncing gitops from s to s+4. A commit without a
// Release-Id trailer is keyed to its config release, as ingestion does.
func (h *skipHarness) sync(gitops string, s int, config bool) {
	keys := events.Keys{Revision: gitops}
	if config {
		keys.ReleaseID = releases.ConfigReleaseID("personal-site", "production", gitops)
	}
	for _, n := range []events.ArgoCDNotification{
		{Trigger: events.TriggerSyncRunning, StartedAt: ptrTime(skipAt(s))},
		{Trigger: events.TriggerSyncSucceeded, StartedAt: ptrTime(skipAt(s)), FinishedAt: ptrTime(skipAt(s + 4))},
	} {
		n.Application, n.Revision = "personal-site", gitops
		at := s
		if n.FinishedAt != nil {
			at = s + 4
		}
		h.add(events.ProviderArgoCD, events.TypeArgoCD, at, keys, n)
	}
}

// newPods records the ReplicaSet a sync at s creates, whose pods carry
// releaseID.
func (h *skipHarness) newPods(hash, releaseID string, s int) {
	h.add(events.ProviderKubernetes, events.TypeReplicaSet, s+1, events.Keys{Workload: "default/personal-site"}, events.ReplicaSet{
		Namespace: "default", Name: "personal-site-" + hash, UID: "rs-" + hash, Deployment: "personal-site",
		PodTemplateHash: hash, CreatedAt: skipAt(s + 1), Replicas: 2, ReleaseID: releaseID})
}

func (h *skipHarness) get(id string) *releases.Release {
	h.t.Helper()
	r, err := h.store.GetRelease(h.ctx, id)
	if err != nil {
		h.t.Fatalf("release %s: %v", id, err)
	}
	return r
}

func stage(r *releases.Release, key string) releases.Stage {
	for _, st := range r.Stages {
		if st.Key == key {
			return st
		}
	}
	return releases.Stage{}
}

func ptrTime(t time.Time) *time.Time { return &t }

// outline is a release's status and stages, to compare projections.
func outline(r releases.Release) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s completed %v |", r.Status, r.CompletedAt)
	for _, st := range r.Stages {
		fmt.Fprintf(&b, " %s=%s %q", st.Key, st.State, st.Summary)
	}
	return b.String()
}

// selfContained checks that a release's exported events project it again
// in an empty store, and that its replay ends at the stored release.
func (h *skipHarness) selfContained(id string) {
	h.t.Helper()
	want := outline(*h.get(id))
	frames, err := h.projector.Timeline(h.ctx, id)
	if err != nil {
		h.t.Fatal(err)
	}
	if len(frames) == 0 || outline(frames[len(frames)-1].Release) != want {
		h.t.Errorf("%s: the replay does not end at the stored release (%d frames)", id, len(frames))
	}
	evs, err := h.projector.RecordedEvents(h.ctx, id)
	if err != nil {
		h.t.Fatal(err)
	}
	fresh := openStore(h.t, h.ctx)
	for _, e := range evs {
		e.ID = 0
		if _, err := fresh.InsertEvent(h.ctx, &e); err != nil {
			h.t.Fatal(err)
		}
	}
	svcs, _ := services.Fixtures()
	if _, err := releases.NewProjector(fresh, svcs, nil).ProjectRelease(h.ctx, id); err != nil {
		h.t.Fatal(err)
	}
	got, err := fresh.GetRelease(h.ctx, id)
	if err != nil {
		h.t.Fatal(err)
	}
	if g := outline(*got); g != want {
		h.t.Errorf("%s from its %d exported events:\n got %s\nwant %s", id, len(evs), g, want)
	}
}

// TestSkippedBumpIsClosedOut: release 1's bump commit is never synced, as
// Argo CD could not render it, and release 2's bump lands and syncs next.
// Argo CD will never go back to release 1's commit, so the release ends,
// skipped like a superseded one, instead of waiting at Reconcile forever.
func TestSkippedBumpIsClosedOut(t *testing.T) {
	h := newSkipHarness(t)
	g1 := strings.Repeat("1", 40)
	g2 := strings.Repeat("2", 40)

	r1 := h.release(1, g1, 0)
	r2 := h.release(2, g2, 50)
	if a := h.get(r1); a.Status != releases.StateRunning || stage(a, "reconcile").State != releases.StatePending {
		t.Fatalf("release 1 before any sync: %s, reconcile %s", a.Status, stage(a, "reconcile").State)
	}

	h.sync(g2, 100, false)
	h.newPods("2222222222", r2, 100)

	a := h.get(r1)
	rc := stage(a, "reconcile")
	if rc.State != releases.StateSkipped || rc.Summary != "Never synced: 2222222 synced after it" {
		t.Errorf("release 1 reconcile %s %q", rc.State, rc.Summary)
	}
	for _, key := range []string{"rollout", "verify"} {
		if st := stage(a, key); st.State != releases.StateSkipped {
			t.Errorf("release 1 %s %s", key, st.State)
		}
	}
	if a.Status != releases.StateSkipped || a.CompletedAt == nil || !a.CompletedAt.Equal(skipAt(100)) {
		t.Errorf("release 1 %s, completed %v", a.Status, a.CompletedAt)
	}
	if a.GitOpsSHA != g1 || a.Superseded {
		t.Errorf("release 1 keeps its GitOps commit: %q, superseded %v", a.GitOpsSHA, a.Superseded)
	}
	if st := stage(h.get(r2), "reconcile"); st.State != releases.StateSucceeded {
		t.Errorf("release 2 reconcile %s", st.State)
	}

	// A restart re-projects history to the same result.
	if _, err := h.projector.RebuildAll(h.ctx); err != nil {
		t.Fatal(err)
	}
	if b := h.get(r1); outline(*b) != outline(*a) {
		t.Errorf("after rebuild:\n got %s\nwant %s", outline(*b), outline(*a))
	}
	h.selfContained(r1)
}

// TestOlderCommitSyncedLateDoesNotCloseOut: Argo CD syncs release 1's
// commit only after release 2's bump landed. That sync is older than
// release 2's commit, so release 2 still waits for its own.
func TestOlderCommitSyncedLateDoesNotCloseOut(t *testing.T) {
	h := newSkipHarness(t)
	g1 := strings.Repeat("1", 40)
	g2 := strings.Repeat("2", 40)

	r1 := h.release(1, g1, 0)
	r2 := h.release(2, g2, 50)
	h.sync(g1, 100, false)
	h.newPods("1111111111", r1, 100)

	if a := h.get(r2); a.Status != releases.StateRunning || stage(a, "reconcile").State != releases.StatePending {
		t.Errorf("release 2: %s, reconcile %s %q", a.Status, stage(a, "reconcile").State, stage(a, "reconcile").Summary)
	}
	if st := stage(h.get(r1), "reconcile"); st.State != releases.StateSucceeded {
		t.Errorf("release 1 reconcile %s", st.State)
	}
}

// TestAdoptedBumpIsNotClosedOut: a human commit lands on top of release 1's
// bump and Argo CD syncs it with the bump inside (rule 2), then release 2's
// bump syncs. Release 1 was deployed, so it keeps the adopted sync.
func TestAdoptedBumpIsNotClosedOut(t *testing.T) {
	h := newSkipHarness(t)
	g1 := strings.Repeat("1", 40)
	g2 := strings.Repeat("2", 40)
	human := strings.Repeat("e", 40)

	r1 := h.release(1, g1, 0)
	h.sync(human, 100, true)
	h.newPods("eeeeeeeeee", r1, 100)
	r2 := h.release(2, g2, 150)
	h.sync(g2, 200, false)
	h.newPods("2222222222", r2, 200)

	a := h.get(r1)
	rc := stage(a, "reconcile")
	if rc.State != releases.StateSucceeded || rc.Summary != "Synced eeeeeee, which includes 1111111" {
		t.Errorf("release 1 reconcile %s %q", rc.State, rc.Summary)
	}
	if a.Status == releases.StateSkipped || stage(a, "rollout").State == releases.StateSkipped {
		t.Errorf("release 1 closed out: %s, rollout %s", a.Status, stage(a, "rollout").State)
	}
	if a.DeployedWith != releases.ConfigReleaseID("personal-site", "production", human) {
		t.Errorf("release 1 deployed with %q", a.DeployedWith)
	}
	h.selfContained(r1)
}
