package ingest

import (
	"errors"
	"slices"
	"sync"
	"time"

	"github.com/spicyhek/mybuilds/internal/events"
)

// maxReasons bounds the distinct ignore and rejection reasons kept per
// provider; the oldest is dropped first.
const maxReasons = 32

// ProviderStatus is what one provider's endpoint has received since the
// server started. mybuilds doctor reads it: a stored event shows a
// connection works, and a rejection says why one does not.
type ProviderStatus struct {
	Provider   string `json:"provider"`
	Configured bool   `json:"configured"`
	// Since is when counting started: the server's start.
	Since        time.Time  `json:"since"`
	Accepted     int64      `json:"accepted"`
	Ignored      int64      `json:"ignored"`
	Rejected     int64      `json:"rejected"`
	LastAccepted *time.Time `json:"last_accepted,omitempty"`
	// Reasons are the distinct ignore and rejection reasons, newest first.
	Reasons []Reason `json:"reasons,omitempty"`
}

// Reason is one distinct reason a request was ignored or rejected.
type Reason struct {
	Outcome string `json:"outcome"` // ignored or rejected
	// Status is a rejection's HTTP status.
	Status int       `json:"status,omitempty"`
	Reason string    `json:"reason"`
	Count  int64     `json:"count"`
	Last   time.Time `json:"last"`
}

type statusBook struct {
	mu        sync.Mutex
	providers map[string]*ProviderStatus
}

func newStatusBook(s Secrets, since time.Time) *statusBook {
	b := &statusBook{providers: map[string]*ProviderStatus{}}
	for p, secret := range map[string]string{
		events.ProviderGitHub: s.GitHubWebhook,
		events.ProviderCI:     s.CIEvents,
		events.ProviderArgoCD: s.ArgoCDToken,
	} {
		b.providers[p] = &ProviderStatus{Provider: p, Configured: secret != "", Since: since}
	}
	return b
}

// record counts one request's result. Server errors are not the sender's
// doing, so they are left out.
func (b *statusBook) record(provider string, res Result, err error, at time.Time) {
	b.mu.Lock()
	defer b.mu.Unlock()
	p, ok := b.providers[provider]
	if !ok {
		return
	}
	switch {
	case err != nil:
		var ie *Error
		if !errors.As(err, &ie) || ie.Status >= 500 && ie.Status != 503 {
			return
		}
		p.Rejected++
		p.addReason(Reason{Outcome: "rejected", Status: ie.Status, Reason: ie.Message}, at)
	case res.Outcome == OutcomeIgnored:
		p.Ignored++
		p.addReason(Reason{Outcome: OutcomeIgnored, Reason: res.Reason}, at)
	default:
		p.Accepted++
		t := at
		p.LastAccepted = &t
	}
}

func (p *ProviderStatus) addReason(r Reason, at time.Time) {
	for i := range p.Reasons {
		if p.Reasons[i].Outcome == r.Outcome && p.Reasons[i].Status == r.Status && p.Reasons[i].Reason == r.Reason {
			p.Reasons[i].Count++
			p.Reasons[i].Last = at
			return
		}
	}
	if len(p.Reasons) == maxReasons {
		oldest := 0
		for i, x := range p.Reasons {
			if x.Last.Before(p.Reasons[oldest].Last) {
				oldest = i
			}
		}
		p.Reasons = slices.Delete(p.Reasons, oldest, oldest+1)
	}
	r.Count, r.Last = 1, at
	p.Reasons = append(p.Reasons, r)
}

// Status returns each provider's status, by provider name.
func (in *Ingester) Status() map[string]ProviderStatus {
	in.status.mu.Lock()
	defer in.status.mu.Unlock()
	out := make(map[string]ProviderStatus, len(in.status.providers))
	for name, p := range in.status.providers {
		c := *p
		c.Reasons = slices.Clone(p.Reasons)
		slices.SortFunc(c.Reasons, func(a, b Reason) int { return b.Last.Compare(a.Last) })
		out[name] = c
	}
	return out
}
