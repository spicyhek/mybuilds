package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/spicyhek/mybuilds/internal/doctor"
)

func TestDoctorCommand(t *testing.T) {
	report := doctor.Report{Version: "1.17.0", CheckedAt: time.Date(2026, 12, 17, 9, 0, 0, 0, time.UTC),
		Sections: []doctor.Section{{Title: "Server", Checks: []doctor.Check{
			{Name: "Service map", Status: doctor.Fail, Detail: "empty", Hint: "List your services."},
		}}}}
	srv := httptest.NewServer(doctor.Handler(func(context.Context) doctor.Report { return report }))
	defer srv.Close()

	run := func(args ...string) (int, string, string) {
		var out, errOut strings.Builder
		code := doctorCommand(args, &out, &errOut)
		return code, out.String(), errOut.String()
	}

	report.OK = 1
	if code, out, _ := run("-url", srv.URL); code != 0 || !strings.Contains(out, "  FAIL  Service map  empty") {
		t.Errorf("no failures counted: exit %d, output:\n%s", code, out)
	}
	report.OK, report.Failures = 0, 1
	if code, out, _ := run("-url", srv.URL+"/"); code != 1 || !strings.Contains(out, "→ List your services.") {
		t.Errorf("a failure: exit %d, want 1; output:\n%s", code, out)
	}
	if code, out, _ := run("-url", srv.URL, "-json"); code != 1 || !strings.Contains(out, `"failures": 1`) {
		t.Errorf("-json: exit %d, output:\n%s", code, out)
	}
	notDoctor := httptest.NewServer(http.NotFoundHandler())
	defer notDoctor.Close()
	if code, _, errOut := run("-url", notDoctor.URL); code != 2 || !strings.Contains(errOut, "404") {
		t.Errorf("a server without /doctor: exit %d, stderr %q", code, errOut)
	}
	if code, _, _ := run("-url", "http://127.0.0.1:1"); code != 2 {
		t.Errorf("an unreachable server: exit %d, want 2", code)
	}

	t.Setenv("MYBUILDS_METRICS_LISTEN", ":9191")
	if got := defaultDoctorURL(); got != "http://localhost:9191" {
		t.Errorf("default URL %q", got)
	}
}
