package storage

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/spicyhek/mybuilds/internal/events"
	"github.com/spicyhek/mybuilds/internal/releases"
)

// Seen is how many events of one kind are stored and when the last arrived.
type Seen struct {
	Count int        `json:"count"`
	Last  *time.Time `json:"last,omitempty"`
}

// Evidence is what is stored for one service, by connection. mybuilds
// doctor reads it to tell which connections have delivered.
type Evidence struct {
	// ByType counts the events linked to the service's releases, by event
	// type.
	ByType map[string]Seen `json:"by_type"`
	// Argo counts the notifications for the service's Argo CD Application,
	// linked to a release or not; Matched counts those linked.
	Argo    Seen `json:"argo"`
	Matched int  `json:"matched"`
	// Runtime counts the runtime watch's events for the workload.
	Runtime Seen `json:"runtime"`
}

// ServiceEvidence returns the stored evidence for a service. application
// and workload (namespace/name) may be empty.
func (s *Store) ServiceEvidence(ctx context.Context, service, application, workload string) (Evidence, error) {
	ev := Evidence{ByType: map[string]Seen{}}
	rows, err := s.db.QueryContext(ctx, `
		SELECT e.type, COUNT(*), MAX(e.received_at)
		FROM releases r JOIN events e ON e.release_uuid = r.uuid
		WHERE r.service = ?
		GROUP BY e.type`, service)
	if err != nil {
		return ev, fmt.Errorf("service evidence: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var typ string
		var seen Seen
		var last sql.NullString
		if err := rows.Scan(&typ, &seen.Count, &last); err != nil {
			return ev, err
		}
		if seen.Last, err = parseNullTime(last); err != nil {
			return ev, err
		}
		ev.ByType[typ] = seen
	}
	if err := rows.Err(); err != nil {
		return ev, err
	}

	if application != "" {
		var last sql.NullString
		if err := s.db.QueryRowContext(ctx, `
			SELECT COUNT(*), COUNT(release_uuid), MAX(received_at) FROM events
			WHERE type = ? AND json_extract(payload, '$.application') = ?`,
			events.TypeArgoCD, application).Scan(&ev.Argo.Count, &ev.Matched, &last); err != nil {
			return ev, fmt.Errorf("argo evidence: %w", err)
		}
		if ev.Argo.Last, err = parseNullTime(last); err != nil {
			return ev, err
		}
	}
	if workload != "" {
		var last sql.NullString
		if err := s.db.QueryRowContext(ctx, `
			SELECT COUNT(*), MAX(received_at) FROM events WHERE workload = ?`,
			workload).Scan(&ev.Runtime.Count, &last); err != nil {
			return ev, fmt.Errorf("runtime evidence: %w", err)
		}
		if ev.Runtime.Last, err = parseNullTime(last); err != nil {
			return ev, err
		}
	}
	return ev, nil
}

// LatestRelease returns the service's newest application release, or nil.
func (s *Store) LatestRelease(ctx context.Context, service string) (*releases.Release, error) {
	list, _, err := s.ListReleasesPage(ctx, ReleaseFilter{Limit: 1, Service: service, Kind: string(releases.KindApplication)})
	if err != nil || len(list) == 0 {
		return nil, err
	}
	return s.GetRelease(ctx, list[0].ReleaseID)
}
