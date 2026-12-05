package config

import "testing"

func TestLabelPrefix(t *testing.T) {
	t.Setenv("MYBUILDS_LABEL_PREFIX", "")
	cfg, err := FromEnv()
	if err != nil || cfg.LabelPrefix != "" {
		t.Fatalf("unset: %q, %v", cfg.LabelPrefix, err)
	}

	t.Setenv("MYBUILDS_LABEL_PREFIX", "delivery.example.org")
	if cfg, err = FromEnv(); err != nil || cfg.LabelPrefix != "delivery.example.org" {
		t.Fatalf("valid: %q, %v", cfg.LabelPrefix, err)
	}

	for _, bad := range []string{"Example.org", "example.org/managed", "-example.org"} {
		t.Setenv("MYBUILDS_LABEL_PREFIX", bad)
		if _, err := FromEnv(); err == nil {
			t.Errorf("%q was accepted", bad)
		}
	}
}
