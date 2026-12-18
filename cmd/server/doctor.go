package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/spicyhek/mybuilds/internal/doctor"
)

// doctorCommand is `mybuilds doctor`: it asks a running server which
// connections work and prints the answer (docs/doctor.md). It exits 1 when
// a check fails and 2 when the server cannot be asked.
func doctorCommand(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("doctor", flag.ContinueOnError)
	fs.SetOutput(stderr)
	url := fs.String("url", defaultDoctorURL(), "the server's metrics listener")
	asJSON := fs.Bool("json", false, "print the report as JSON")
	fs.Usage = func() {
		fmt.Fprintln(stderr, "usage: mybuilds doctor [-url URL] [-json]")
		fmt.Fprintln(stderr, "\nChecks each connection a running mybuilds server depends on and says which one is missing.")
		fmt.Fprintln(stderr, "In a cluster: kubectl -n mybuilds exec deploy/mybuilds -c mybuilds -- /mybuilds doctor")
		fmt.Fprintln(stderr)
		fs.PrintDefaults()
	}
	if err := fs.Parse(args); err != nil {
		if err == flag.ErrHelp {
			return 0
		}
		return 2
	}

	// The public checks take up to 10 seconds each, run together.
	client := &http.Client{Timeout: 30 * time.Second}
	resp, err := client.Get(strings.TrimSuffix(*url, "/") + "/doctor?format=json")
	if err != nil {
		fmt.Fprintf(stderr, "mybuilds doctor: %v\n", err)
		return 2
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil || resp.StatusCode != http.StatusOK {
		fmt.Fprintf(stderr, "mybuilds doctor: %s answered %s %v\n", *url, resp.Status, err)
		return 2
	}
	var report doctor.Report
	if err := json.Unmarshal(body, &report); err != nil {
		fmt.Fprintf(stderr, "mybuilds doctor: %s is not a mybuilds doctor report: %v\n", *url, err)
		return 2
	}

	if *asJSON {
		_, err = stdout.Write(body)
	} else {
		err = doctor.Render(stdout, report)
	}
	if err != nil {
		fmt.Fprintf(stderr, "mybuilds doctor: %v\n", err)
		return 2
	}
	if report.Failures > 0 {
		return 1
	}
	return 0
}

// defaultDoctorURL is the metrics listener of a server in the same pod or
// on this machine.
func defaultDoctorURL() string {
	addr := os.Getenv("MYBUILDS_METRICS_LISTEN")
	if addr == "" {
		addr = ":9090"
	}
	if strings.HasPrefix(addr, ":") {
		addr = "localhost" + addr
	}
	return "http://" + addr
}
