// Package doctor checks each connection mybuilds depends on and says which
// one is missing: the ingestion secrets, each repository's GitHub webhook,
// the release workflow's reports, Argo CD Notifications, the runtime watch's
// access and labels, and each service's public check (docs/doctor.md).
//
// It reads what the server already has: stored events, what each endpoint
// received since startup, and the runtime watch's cache. The only request it
// makes is one to each service's verify URL.
package doctor

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/spicyhek/mybuilds/internal/events"
	"github.com/spicyhek/mybuilds/internal/ingest"
	"github.com/spicyhek/mybuilds/internal/kube"
	"github.com/spicyhek/mybuilds/internal/releases"
	"github.com/spicyhek/mybuilds/internal/services"
	"github.com/spicyhek/mybuilds/internal/storage"
)

// Status is a check's result.
type Status string

const (
	OK   Status = "ok"
	Warn Status = "warn"
	Fail Status = "fail"
	// Skip is a check that does not apply, such as Rollout for a service
	// without a workload.
	Skip Status = "skip"
)

// Check is one connection's result. Hint says what to do about a warning
// or failure.
type Check struct {
	Name   string `json:"name"`
	Status Status `json:"status"`
	Detail string `json:"detail"`
	Hint   string `json:"hint,omitempty"`
}

// Section groups the checks of the instance or of one service.
type Section struct {
	Title  string  `json:"title"`
	Checks []Check `json:"checks"`
}

// Report is the result of a run.
type Report struct {
	Version   string    `json:"version"`
	ReleaseID string    `json:"release_id"`
	CheckedAt time.Time `json:"checked_at"`
	OK        int       `json:"ok"`
	Warnings  int       `json:"warnings"`
	Failures  int       `json:"failures"`
	Sections  []Section `json:"sections"`
}

// Store is what doctor reads from storage.
type Store interface {
	SchemaVersion(ctx context.Context) (int, error)
	ServiceEvidence(ctx context.Context, service, application, workload string) (storage.Evidence, error)
	LatestRelease(ctx context.Context, service string) (*releases.Release, error)
}

// Watch is the runtime watch.
type Watch interface {
	Status() kube.WatchStatus
	Deployment(namespace, name string) kube.DeploymentInfo
}

// Prober requests a service's verify URL, as the verifier does.
type Prober interface {
	Check(ctx context.Context, v services.Verify, releaseID string, at time.Time) events.VerifyCheck
}

// Options are the server's parts and settings.
type Options struct {
	Version     string
	ReleaseID   string
	Fixtures    bool
	LabelPrefix string
	Services    services.Map
	Store       Store
	// Ingest returns each provider's status, by provider.
	Ingest func() map[string]ingest.ProviderStatus
	// Watch is nil when the runtime watch is not running; WatchOff says
	// why.
	Watch    Watch
	WatchOff string
	// Verifier is whether the verifier runs.
	Verifier bool
	// JobPoller is whether running jobs' steps are polled.
	JobPoller bool
	// Queue is whether the SQS consumer runs.
	Queue bool
	// Prober checks verify URLs; nil skips the request.
	Prober Prober
	Now    func() time.Time
}

// Run checks everything and returns the report.
func Run(ctx context.Context, o Options) Report {
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.LabelPrefix == "" {
		o.LabelPrefix = kube.DefaultLabelPrefix
	}
	now := o.Now().UTC()
	d := &run{o: o, now: now, ingest: map[string]ingest.ProviderStatus{}}
	if o.Ingest != nil {
		d.ingest = o.Ingest()
	}
	if o.Watch != nil {
		d.watch = o.Watch.Status()
	}

	r := Report{Version: o.Version, ReleaseID: o.ReleaseID, CheckedAt: now}
	r.Sections = append(r.Sections, d.instance(ctx))

	// Each service's public check is a network request; run them together.
	svcs := o.Services.Services()
	sections := make([]Section, len(svcs))
	var wg sync.WaitGroup
	for i, svc := range svcs {
		wg.Go(func() { sections[i] = d.service(ctx, svc) })
	}
	wg.Wait()
	r.Sections = append(r.Sections, sections...)

	for _, s := range r.Sections {
		for _, c := range s.Checks {
			switch c.Status {
			case OK:
				r.OK++
			case Warn:
				r.Warnings++
			case Fail:
				r.Failures++
			}
		}
	}
	return r
}

type run struct {
	o      Options
	now    time.Time
	ingest map[string]ingest.ProviderStatus
	watch  kube.WatchStatus
}

// provider describes one ingestion endpoint for messages.
type provider struct {
	key, name, path, secret, mismatch string
}

var providers = []provider{
	{events.ProviderGitHub, "GitHub webhooks", "/hooks/github", "MYBUILDS_GITHUB_WEBHOOK_SECRET",
		"A repository webhook's secret differs from MYBUILDS_GITHUB_WEBHOOK_SECRET."},
	{events.ProviderCI, "CI events", "/api/v1/ci-events", "MYBUILDS_CI_EVENT_SECRET",
		"A workflow's MYBUILDS_CI_EVENT_SECRET secret, passed to the report action, differs from mybuilds' MYBUILDS_CI_EVENT_SECRET."},
	{events.ProviderArgoCD, "Argo CD notifications", "/hooks/argocd", "MYBUILDS_ARGOCD_TOKEN",
		"mybuilds-argocd-token in argocd-notifications-secret differs from MYBUILDS_ARGOCD_TOKEN, or the webhook's Authorization header is not \"Bearer $mybuilds-argocd-token\"."},
}

func (d *run) instance(ctx context.Context) Section {
	s := Section{Title: "Server"}
	add := func(c Check) { s.Checks = append(s.Checks, c) }

	if d.o.Fixtures {
		add(Check{Name: "Mode", Status: Warn, Detail: "fixture mode: recorded releases, no runtime watch or verifier",
			Hint: "Unset MYBUILDS_FIXTURES to track real releases."})
	}

	n := len(d.o.Services.Services())
	if n == 0 {
		add(Check{Name: "Service map", Status: Fail, Detail: "empty, so no release is tracked",
			Hint: "List your services under services: in the chart values, or set MYBUILDS_SERVICES_FILE."})
	} else {
		add(Check{Name: "Service map", Status: OK, Detail: plural(n, "service")})
	}

	if v, err := d.o.Store.SchemaVersion(ctx); err != nil {
		add(Check{Name: "Database", Status: Fail, Detail: err.Error()})
	} else {
		add(Check{Name: "Database", Status: OK, Detail: fmt.Sprintf("schema version %d", v)})
	}

	for _, p := range providers {
		add(d.endpoint(p))
	}

	add(d.watchCheck())

	switch {
	case d.o.Verifier:
		add(Check{Name: "Verifier", Status: OK, Detail: "on"})
	case d.o.Fixtures:
		add(Check{Name: "Verifier", Status: Skip, Detail: "off in fixture mode"})
	default:
		add(Check{Name: "Verifier", Status: Warn, Detail: "off, so Verify stays unknown",
			Hint: "Set verifier.enabled (MYBUILDS_VERIFIER=auto)."})
	}
	if d.o.JobPoller {
		add(Check{Name: "Job poller", Status: OK, Detail: "on: running jobs show their steps"})
	} else {
		add(Check{Name: "Job poller", Status: Skip, Detail: "off: running jobs show only their start and end",
			Hint: "Optional: MYBUILDS_GITHUB_TOKEN, a token with Actions: Read-only, turns it on."})
	}
	if d.o.Queue {
		add(Check{Name: "Queue consumer", Status: OK, Detail: "on"})
	}
	add(Check{Name: "Label prefix", Status: OK, Detail: d.o.LabelPrefix})
	return s
}

func (d *run) endpoint(p provider) Check {
	st := d.ingest[p.key]
	c := Check{Name: p.name}
	if !st.Configured {
		c.Status, c.Detail = Warn, fmt.Sprintf("not configured, so POST %s answers 503", p.path)
		c.Hint = fmt.Sprintf("Add %s to the ingest Secret, then restart mybuilds.", p.secret)
		if st.Rejected > 0 {
			c.Status = Fail
			c.Detail += fmt.Sprintf(" (%s since start)", plural(int(st.Rejected), "request"))
		}
		return c
	}

	var auth, other *ingest.Reason
	for i, r := range st.Reasons {
		if r.Outcome != "rejected" {
			continue
		}
		if r.Status == 401 && auth == nil {
			auth = &st.Reasons[i]
		} else if r.Status != 401 && other == nil {
			other = &st.Reasons[i]
		}
	}
	// An authentication failure newer than the last accepted request means
	// a sender has the wrong secret now; an older one may be fixed already.
	if auth != nil && (st.LastAccepted == nil || auth.Last.After(*st.LastAccepted)) {
		c.Status = Fail
		c.Detail = fmt.Sprintf("%s rejected (401 %s), last %s", plural(int(auth.Count), "request"), auth.Reason, d.ago(auth.Last))
		c.Hint = p.mismatch
		return c
	}
	if other != nil && (st.LastAccepted == nil || other.Last.After(*st.LastAccepted)) {
		c.Status = Warn
		c.Detail = fmt.Sprintf("%s rejected (%d %s), last %s", plural(int(other.Count), "request"), other.Status, other.Reason, d.ago(other.Last))
		c.Hint = "The sender's payload does not match what mybuilds expects (docs/ingestion.md)."
		return c
	}
	c.Status = OK
	if st.LastAccepted == nil {
		c.Detail = fmt.Sprintf("configured; nothing received since start (%s)", d.ago(st.Since))
	} else {
		c.Detail = fmt.Sprintf("%d accepted since start, last %s", st.Accepted, d.ago(*st.LastAccepted))
	}
	return c
}

func (d *run) watchCheck() Check {
	c := Check{Name: "Runtime watch"}
	if d.o.Watch == nil {
		c.Status, c.Detail = Skip, orDefault(d.o.WatchOff, "off")+", so Rollout stays unknown"
		return c
	}
	st := d.watch
	if !st.Started {
		c.Status, c.Detail = Skip, "idle: no service has a workload"
		return c
	}
	var failing, syncing []string
	for _, ns := range st.Namespaces {
		switch {
		case !ns.Synced && ns.Error != "":
			failing = append(failing, fmt.Sprintf("%s (%s)", ns.Namespace, ns.Error))
		case !ns.Synced:
			syncing = append(syncing, ns.Namespace)
		}
	}
	switch {
	case len(failing) > 0:
		c.Status = Fail
		c.Detail = "cannot list " + strings.Join(failing, "; ")
		c.Hint = "Give mybuilds' ServiceAccount get, list and watch on deployments, replicasets (apps) and pods in each namespace: the chart's runtimeWatch Role, created for each service's workload namespace."
	case len(syncing) > 0:
		c.Status, c.Detail = Warn, "still listing "+strings.Join(syncing, ", ")
	default:
		c.Status = OK
		names := make([]string, len(st.Namespaces))
		for i, ns := range st.Namespaces {
			names[i] = ns.Namespace
		}
		c.Detail = fmt.Sprintf("watching %s with %s", strings.Join(names, ", "), st.Selector)
		if st.SyncedAt != nil {
			c.Detail += ", synced " + d.ago(*st.SyncedAt)
		}
	}
	return c
}

func (d *run) service(ctx context.Context, svc services.Service) Section {
	s := Section{Title: fmt.Sprintf("%s (%s)", svc.Name, svc.Environment)}
	add := func(c Check) { s.Checks = append(s.Checks, c) }

	app, workload := svc.ArgoCDApplication, ""
	if svc.Workload != nil {
		workload = svc.WorkloadKey()
	}
	ev, err := d.o.Store.ServiceEvidence(ctx, svc.Name, app, workload)
	if err != nil {
		add(Check{Name: "Evidence", Status: Fail, Detail: err.Error()})
		return s
	}
	latest, err := d.o.Store.LatestRelease(ctx, svc.Name)
	if err != nil {
		add(Check{Name: "Latest release", Status: Fail, Detail: err.Error()})
		return s
	}

	runs := ev.ByType[events.TypeWorkflowRun]
	add(d.runsCheck(svc, runs))
	add(d.jobsCheck(svc, runs, ev.ByType[events.TypeWorkflowJob]))
	add(d.reportCheck("Release report", "release.published", runs, ev.ByType[events.TypeReleasePublished]))
	gitops := ev.ByType[events.TypeGitOpsUpdated]
	if sup := ev.ByType[events.TypeGitOpsSuperseded]; sup.Count > 0 {
		gitops = merge(gitops, sup)
	}
	add(d.reportCheck("GitOps report", "gitops.updated", runs, gitops))
	add(d.argoCheck(svc, ev, gitops))
	add(d.workloadCheck(svc, ev.Runtime))
	add(d.verifyCheck(ctx, svc, latest))
	add(d.latestCheck(svc, latest))
	return s
}

func (d *run) runsCheck(svc services.Service, runs storage.Seen) Check {
	c := Check{Name: "Workflow runs"}
	if !d.ingest[events.ProviderGitHub].Configured {
		c.Status, c.Detail = Skip, "GitHub ingestion is not configured (see Server)"
		return c
	}
	if runs.Count > 0 {
		c.Status, c.Detail = OK, d.seen(runs)
		return c
	}
	// A delivery for the repository that was ignored names the mismatch.
	for _, r := range d.ingest[events.ProviderGitHub].Reasons {
		if r.Outcome == ingest.OutcomeIgnored && strings.Contains(r.Reason, " in "+svc.Repository+" ") {
			c.Status = Warn
			c.Detail = fmt.Sprintf("none tracked; ignored: %s (last %s)", r.Reason, d.ago(r.Last))
			c.Hint = fmt.Sprintf("The service map's workflow is %s. Set it to the path of the release workflow, as GitHub reports it.", svc.Workflow)
			return c
		}
	}
	c.Status, c.Detail = Warn, "none received"
	c.Hint = fmt.Sprintf("Add a webhook to %s: payload URL <mybuilds>/hooks/github, content type application/json, the MYBUILDS_GITHUB_WEBHOOK_SECRET value, and the Workflow runs and Workflow jobs events. Releases are push runs of %s on %s.",
		svc.Repository, svc.Workflow, svc.Branch)
	return c
}

func (d *run) jobsCheck(svc services.Service, runs, jobs storage.Seen) Check {
	c := Check{Name: "Workflow jobs"}
	switch {
	case jobs.Count > 0:
		c.Status, c.Detail = OK, d.seen(jobs)
	case runs.Count == 0:
		c.Status, c.Detail = Skip, "waiting for a workflow run"
	default:
		c.Status, c.Detail = Warn, "runs arrive but no jobs, so Build and Publish stay unknown"
		c.Hint = fmt.Sprintf("Turn on the Workflow jobs event in %s's webhook.", svc.Repository)
	}
	return c
}

func (d *run) reportCheck(name, typ string, runs, got storage.Seen) Check {
	c := Check{Name: name}
	switch {
	case !d.ingest[events.ProviderCI].Configured:
		c.Status, c.Detail = Skip, "CI ingestion is not configured (see Server)"
	case got.Count > 0:
		c.Status, c.Detail = OK, d.seen(got)
	case runs.Count == 0:
		c.Status, c.Detail = Skip, "waiting for a workflow run"
	default:
		c.Status, c.Detail = Warn, "runs arrive but no "+typ+" event"
		c.Hint = fmt.Sprintf("Add spicyhek/mybuilds/actions/report@v1 with type %s to the release workflow (docs/actions.md). Its step's warnings say why a report failed.", typ)
	}
	return c
}

func (d *run) argoCheck(svc services.Service, ev storage.Evidence, gitops storage.Seen) Check {
	c := Check{Name: "Argo CD sync"}
	switch {
	case svc.ArgoCDApplication == "":
		c.Status, c.Detail = Skip, "argocd_application is not set, so Reconcile stays unknown"
	case !d.ingest[events.ProviderArgoCD].Configured:
		c.Status, c.Detail = Skip, "Argo CD ingestion is not configured (see Server)"
	case ev.Argo.Count == 0:
		c.Status, c.Detail = Warn, fmt.Sprintf("no notification for Application %s", svc.ArgoCDApplication)
		c.Hint = fmt.Sprintf("Merge charts/mybuilds/extras/argocd-notifications-cm.yaml into argocd-notifications-cm and subscribe %s to the four mybuilds triggers (charts/mybuilds/README.md). argocd-notifications-controller's log names failed sends.", svc.ArgoCDApplication)
	case ev.Matched == 0 && gitops.Count > 0:
		c.Status = Warn
		c.Detail = fmt.Sprintf("%s for %s, none matching a release", plural(ev.Argo.Count, "notification"), svc.ArgoCDApplication)
		c.Hint = "Argo CD's synced revision must be the commit bump-gitops reports: the Application must track the repository and branch the action pushes to."
	default:
		c.Status, c.Detail = OK, d.seen(ev.Argo)
	}
	return c
}

func (d *run) workloadCheck(svc services.Service, runtime storage.Seen) Check {
	c := Check{Name: "Workload"}
	w := svc.Workload
	switch {
	case w == nil:
		c.Status, c.Detail = Skip, "no workload, so Rollout stays unknown"
		return c
	case d.o.Watch == nil:
		c.Status, c.Detail = Skip, "runtime watch "+orDefault(d.o.WatchOff, "off")
		return c
	}
	for _, ns := range d.watch.Namespaces {
		if ns.Namespace == w.Namespace && !ns.Synced {
			c.Status, c.Detail = Skip, "runtime watch cannot list "+w.Namespace+" yet (see Server)"
			return c
		}
	}
	managed := d.o.LabelPrefix + "/managed"
	info := d.o.Watch.Deployment(w.Namespace, w.Deployment)
	switch {
	case !info.Found:
		c.Status = Fail
		c.Detail = fmt.Sprintf("no Deployment %s with %s=true", svc.WorkloadKey(), managed)
		c.Hint = fmt.Sprintf("Label the Deployment and its pod template %s: \"true\". The prefix is mybuilds' labelPrefix (MYBUILDS_LABEL_PREFIX).", managed)
	case info.ReleaseID == "":
		c.Status = Warn
		c.Detail = fmt.Sprintf("%s has no %s/release-id pod annotation", svc.WorkloadKey(), d.o.LabelPrefix)
		c.Hint = fmt.Sprintf("bump-gitops writes it on each release; pass it label-prefix: %s.", d.o.LabelPrefix)
	default:
		c.Status = OK
		c.Detail = fmt.Sprintf("%s runs %s", svc.WorkloadKey(), info.ReleaseID)
		if runtime.Last != nil {
			c.Detail += ", last change " + d.ago(*runtime.Last)
		}
	}
	return c
}

func (d *run) verifyCheck(ctx context.Context, svc services.Service, latest *releases.Release) Check {
	c := Check{Name: "Public check"}
	switch {
	case svc.Verify == nil:
		c.Status, c.Detail = Skip, "no verify URL, so Verify stays unknown"
		return c
	case d.o.Prober == nil:
		c.Status, c.Detail = Skip, "not requested"
		return c
	}
	want := ""
	if latest != nil {
		want = latest.ReleaseID
	}
	res := d.o.Prober.Check(ctx, *svc.Verify, want, d.now)
	switch {
	case res.StatusCode == 0 || !statusAllowed(*svc.Verify, res.StatusCode):
		c.Status = Fail
		c.Detail = fmt.Sprintf("%s: %s", svc.Verify.URL, orDefault(res.Reason, res.Error))
		c.Hint = "mybuilds requests the URL from its own pod, through the public route, as the verifier does."
	case res.ObservedReleaseID == "":
		c.Status = Warn
		c.Detail = fmt.Sprintf("%s answers HTTP %d without an X-Release-ID header", svc.Verify.URL, res.StatusCode)
		c.Hint = "Serve the header from the RELEASE_ID environment variable, which bump-gitops sets on each release (its release-id-env input)."
	case res.HealthOK != nil && !*res.HealthOK:
		c.Status = Warn
		c.Detail = fmt.Sprintf("%s answers HTTP %d, but its body fails %s = %s", svc.Verify.URL, res.StatusCode,
			svc.Verify.HealthBody.Field, svc.Verify.HealthBody.Value)
	default:
		c.Status = OK
		c.Detail = fmt.Sprintf("HTTP %d in %d ms, serving %s", res.StatusCode, res.LatencyMS, res.ObservedReleaseID)
	}
	return c
}

func (d *run) latestCheck(svc services.Service, r *releases.Release) Check {
	c := Check{Name: "Latest release"}
	if r == nil {
		c.Status, c.Detail = Warn, "none yet"
		c.Hint = fmt.Sprintf("Push a commit to %s of %s.", svc.Branch, svc.Repository)
		return c
	}
	var unknown []string
	for _, st := range r.Stages {
		if st.State == releases.StateUnknown {
			unknown = append(unknown, st.Key)
		}
	}
	c.Detail = fmt.Sprintf("%s, %s, created %s", r.ReleaseID, r.Status, d.ago(r.CreatedAt))
	if len(unknown) > 0 {
		c.Status = Warn
		c.Detail += "; unknown: " + strings.Join(unknown, ", ")
		c.Hint = "The checks above name the missing connection."
	} else {
		c.Status = OK
	}
	return c
}

func statusAllowed(v services.Verify, code int) bool {
	return slices.Contains(v.Status(), code)
}

func merge(a, b storage.Seen) storage.Seen {
	out := storage.Seen{Count: a.Count + b.Count, Last: a.Last}
	if b.Last != nil && (out.Last == nil || b.Last.After(*out.Last)) {
		out.Last = b.Last
	}
	return out
}

func (d *run) seen(s storage.Seen) string {
	if s.Last == nil {
		return fmt.Sprintf("%d received", s.Count)
	}
	return fmt.Sprintf("%d received, last %s", s.Count, d.ago(*s.Last))
}

// ago renders t relative to the run, such as "3m ago".
func (d *run) ago(t time.Time) string {
	dur := d.now.Sub(t)
	switch {
	case dur < time.Minute:
		return "just now"
	case dur < time.Hour:
		return fmt.Sprintf("%dm ago", int(dur.Minutes()))
	case dur < 48*time.Hour:
		return fmt.Sprintf("%dh ago", int(dur.Hours()))
	default:
		return fmt.Sprintf("%dd ago", int(dur.Hours()/24))
	}
}

func plural(n int, noun string) string {
	if n == 1 {
		return "1 " + noun
	}
	return fmt.Sprintf("%d %ss", n, noun)
}

func orDefault(s, def string) string {
	if s == "" {
		return def
	}
	return s
}
