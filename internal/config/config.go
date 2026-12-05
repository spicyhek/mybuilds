// Package config reads the server configuration from the environment.
package config

import (
	"errors"
	"fmt"
	"log/slog"
	"os"
	"strconv"

	"k8s.io/apimachinery/pkg/util/validation"
)

// Config holds everything the server needs at startup.
type Config struct {
	// Listen is the address of the public HTTP server: UI, read API and health.
	Listen string
	// MetricsListen is the address of the cluster-internal /metrics server.
	MetricsListen string
	// DBPath is the SQLite database file. Its directory is created if missing.
	DBPath string
	// Fixtures inserts sample releases at startup, for UI work and screenshots.
	Fixtures bool
	// ReleaseID is this deployment's own release ID, returned on /healthz.
	ReleaseID string
	// LogLevel is the minimum level written to the log.
	LogLevel slog.Level
	// ServicesFile is the service map. Unset, nothing is tracked, except in
	// fixture mode, which uses the fixtures' own map.
	ServicesFile string
	// LabelPrefix is the domain of the label that marks watched workloads
	// and of the release-ID annotation, e.g. <prefix>/managed=true. Empty
	// means the runtime watch's default.
	LabelPrefix string
	// Ingestion secrets. An empty secret disables that endpoint. They are
	// never logged.
	GitHubWebhookSecret string
	CIEventSecret       string
	ArgoCDToken         string
	// RuntimeWatch is "auto", which starts the Kubernetes watch when running
	// in a cluster, or "off".
	RuntimeWatch string
	// Verifier is "auto", which runs the public checks unless in fixture
	// mode, or "off".
	Verifier string
	// GitHubToken lets the job poller read running jobs' steps from the
	// REST API (docs/ingestion.md). Unset, steps update only when a job
	// starts and ends. Never logged.
	GitHubToken string
	// JobPoller is "auto", which polls when GitHubToken is set and not in
	// fixture mode, or "off".
	JobPoller string
	// SQSQueueURL enables the off-cluster ingestion buffer's consumer
	// (docs/buffer.md). The region is read from the URL unless SQSRegion
	// is set.
	SQSQueueURL        string
	SQSRegion          string
	SQSAccessKeyID     string
	SQSSecretAccessKey string
}

// String hides the secrets, so a logged Config never leaks them.
func (c Config) String() string {
	set := func(s string) string {
		if s == "" {
			return "unset"
		}
		return "set"
	}
	return fmt.Sprintf("listen=%s metrics=%s db=%s fixtures=%t services_file=%q label_prefix=%q github_secret=%s ci_secret=%s argocd_token=%s github_token=%s",
		c.Listen, c.MetricsListen, c.DBPath, c.Fixtures, c.ServicesFile, c.LabelPrefix,
		set(c.GitHubWebhookSecret), set(c.CIEventSecret), set(c.ArgoCDToken), set(c.GitHubToken))
}

// FromEnv builds a Config from MYBUILDS_* variables, with defaults for local use.
func FromEnv() (Config, error) {
	cfg := Config{
		Listen:        envOr("MYBUILDS_LISTEN", ":8080"),
		MetricsListen: envOr("MYBUILDS_METRICS_LISTEN", ":9090"),
		DBPath:        envOr("MYBUILDS_DB_PATH", "data/mybuilds.db"),
		ReleaseID:     envOr("RELEASE_ID", "unknown"),
		ServicesFile:  os.Getenv("MYBUILDS_SERVICES_FILE"),
		LabelPrefix:   os.Getenv("MYBUILDS_LABEL_PREFIX"),

		GitHubWebhookSecret: os.Getenv("MYBUILDS_GITHUB_WEBHOOK_SECRET"),
		CIEventSecret:       os.Getenv("MYBUILDS_CI_EVENT_SECRET"),
		ArgoCDToken:         os.Getenv("MYBUILDS_ARGOCD_TOKEN"),
		RuntimeWatch:        envOr("MYBUILDS_RUNTIME_WATCH", "auto"),
		Verifier:            envOr("MYBUILDS_VERIFIER", "auto"),
		GitHubToken:         os.Getenv("MYBUILDS_GITHUB_TOKEN"),
		JobPoller:           envOr("MYBUILDS_JOB_POLLER", "auto"),
		SQSQueueURL:         os.Getenv("MYBUILDS_SQS_QUEUE_URL"),
		SQSRegion:           os.Getenv("MYBUILDS_SQS_REGION"),
		SQSAccessKeyID:      os.Getenv("MYBUILDS_SQS_ACCESS_KEY_ID"),
		SQSSecretAccessKey:  os.Getenv("MYBUILDS_SQS_SECRET_ACCESS_KEY"),
	}
	if cfg.Verifier != "auto" && cfg.Verifier != "off" {
		return cfg, fmt.Errorf("MYBUILDS_VERIFIER: %q is not auto or off", cfg.Verifier)
	}
	if cfg.JobPoller != "auto" && cfg.JobPoller != "off" {
		return cfg, fmt.Errorf("MYBUILDS_JOB_POLLER: %q is not auto or off", cfg.JobPoller)
	}
	if cfg.RuntimeWatch != "auto" && cfg.RuntimeWatch != "off" {
		return cfg, fmt.Errorf("MYBUILDS_RUNTIME_WATCH: %q is not auto or off", cfg.RuntimeWatch)
	}
	if cfg.LabelPrefix != "" {
		if errs := validation.IsDNS1123Subdomain(cfg.LabelPrefix); len(errs) > 0 {
			return cfg, fmt.Errorf("MYBUILDS_LABEL_PREFIX: %q is not a DNS subdomain: %s", cfg.LabelPrefix, errs[0])
		}
	}
	if cfg.SQSQueueURL != "" && (cfg.SQSAccessKeyID == "" || cfg.SQSSecretAccessKey == "") {
		return cfg, errors.New("MYBUILDS_SQS_QUEUE_URL needs MYBUILDS_SQS_ACCESS_KEY_ID and MYBUILDS_SQS_SECRET_ACCESS_KEY")
	}

	fixtures, err := envBool("MYBUILDS_FIXTURES", false)
	if err != nil {
		return cfg, err
	}
	cfg.Fixtures = fixtures

	if err := cfg.LogLevel.UnmarshalText([]byte(envOr("MYBUILDS_LOG_LEVEL", "info"))); err != nil {
		return cfg, fmt.Errorf("MYBUILDS_LOG_LEVEL: %w", err)
	}
	return cfg, nil
}

func envOr(key, fallback string) string {
	if v, ok := os.LookupEnv(key); ok && v != "" {
		return v
	}
	return fallback
}

func envBool(key string, fallback bool) (bool, error) {
	v, ok := os.LookupEnv(key)
	if !ok || v == "" {
		return fallback, nil
	}
	b, err := strconv.ParseBool(v)
	if err != nil {
		return fallback, fmt.Errorf("%s: %q is not a boolean", key, v)
	}
	return b, nil
}
