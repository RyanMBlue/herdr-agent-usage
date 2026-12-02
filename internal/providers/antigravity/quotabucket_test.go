package antigravity

import "testing"

func TestParseQuotaBucket(t *testing.T) {
	cases := []struct {
		id, pool, label string
		minutes         int // 0: unknown
	}{
		{"gemini-5h", "gem", "Gemini 5-hour", 300},
		{"gemini-weekly", "gem", "Gemini weekly", 10080},
		{"3p-5h", "3p", "third-party 5-hour", 300},
		{"3p-weekly", "3p", "third-party weekly", 10080},
		{"flash-daily", "flash", "flash daily", 1440},
		{"gemini-pro-30m", "gemini-pro", "gemini-pro 30-minute", 30},
		{"3p-2d", "3p", "third-party 2-day", 2880},
		{"imagen-burst", "imagen-burst", "imagen-burst", 0},
		{"solo", "solo", "solo", 0},
		{"-5h", "-5h", "-5h", 0},
		{"gemini-0h", "gemini-0h", "gemini-0h", 0},
	}
	for _, tc := range cases {
		got := ParseQuotaBucket(tc.id)
		minutes := 0
		if got.WindowMinutes != nil {
			minutes = *got.WindowMinutes
		}
		if got.ID != tc.id || got.Pool != tc.pool || got.Label != tc.label || minutes != tc.minutes {
			t.Errorf("ParseQuotaBucket(%q) = {%s %s %s %d}, want {%s %s %d}", tc.id, got.ID, got.Pool, got.Label, minutes, tc.pool, tc.label, tc.minutes)
		}
	}
}
