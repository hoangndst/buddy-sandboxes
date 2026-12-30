package gateway

import (
	"testing"
	"time"
)

func TestFormatScheduleNextRunLocal(t *testing.T) {
	ts := time.Date(2027, time.January, 1, 18, 0, 0, 0, time.UTC)

	tests := []struct {
		name      string
		nextRunAt time.Time
		tz        string
		want      string
	}{
		{
			name:      "valid IANA timezone",
			nextRunAt: ts,
			tz:        "America/Chicago",
			want:      "Fri 2027-01-01 12:00:00 CST",
		},
		{
			name:      "valid timezone with surrounding whitespace",
			nextRunAt: ts,
			tz:        "  America/New_York  ",
			want:      "Fri 2027-01-01 13:00:00 EST",
		},
		{
			name:      "empty timezone falls back to UTC",
			nextRunAt: ts,
			tz:        "",
			want:      "Fri 2027-01-01 18:00:00 UTC",
		},
		{
			name:      "invalid timezone falls back to UTC",
			nextRunAt: ts,
			tz:        "Not/A_Zone",
			want:      "Fri 2027-01-01 18:00:00 UTC",
		},
		{
			name:      "zero NextRunAt returns empty string",
			nextRunAt: time.Time{},
			tz:        "America/Chicago",
			want:      "",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := formatScheduleNextRunLocal(tc.nextRunAt, tc.tz); got != tc.want {
				t.Fatalf("formatScheduleNextRunLocal(%v, %q) = %q, want %q", tc.nextRunAt, tc.tz, got, tc.want)
			}
		})
	}
}
