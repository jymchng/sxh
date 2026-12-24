package config

import (
	"strings"
	"testing"
	"time"
)

// The default deadline is checked against the maximum that applies:
// monitors.max_deadline when set, else the 30-minute default (it was
// checked against 10 minutes, so a 20m default was refused although
// monitors run up to 30m).
func TestMonitorDefaultDeadlineAgainstDefaultMaximum(t *testing.T) {
	for _, tc := range []struct {
		def, max time.Duration
		wantErr  string
	}{
		{20 * time.Minute, 0, ""},
		{30 * time.Minute, 0, ""},
		{31 * time.Minute, 0, "exceeds the default max_deadline (30m0s)"},
		{31 * time.Minute, time.Hour, ""},
		{11 * time.Minute, 10 * time.Minute, "exceeds monitors.max_deadline"},
	} {
		c := Default()
		c.Monitors.DefaultDeadline, c.Monitors.MaxDeadline = Duration(tc.def), Duration(tc.max)
		err := validateProcsArea(&c)
		switch {
		case tc.wantErr == "" && err != nil:
			t.Errorf("default %s, max %s: %v", tc.def, tc.max, err)
		case tc.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tc.wantErr)):
			t.Errorf("default %s, max %s: err %v, want %q", tc.def, tc.max, err, tc.wantErr)
		}
	}
}
