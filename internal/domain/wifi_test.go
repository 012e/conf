package domain

import "testing"

func TestWifiSignalPercent(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		raw  int16
		want int
	}{
		{name: "strong zero dBm", raw: 0, want: 100},
		{name: "threshold -50 dBm", raw: -5000, want: 100},
		{name: "above threshold -49 dBm", raw: -4900, want: 100},
		{name: "mid -60 dBm", raw: -6000, want: 80},
		{name: "mid -75 dBm", raw: -7500, want: 50},
		{name: "weak -90 dBm", raw: -9000, want: 20},
		{name: "floor -100 dBm", raw: -10000, want: 0},
		{name: "below floor -115 dBm", raw: -11500, want: 0},
		{name: "truncates toward zero", raw: -5099, want: 100},
		{name: "truncates -6099 to -60", raw: -6099, want: 80},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := WifiSignalPercent(tc.raw); got != tc.want {
				t.Errorf("WifiSignalPercent(%d) = %d, want %d", tc.raw, got, tc.want)
			}
		})
	}
}

func TestEscapeWifiQRValue(t *testing.T) {
	t.Parallel()
	tests := []struct {
		in   string
		want string
	}{
		{in: "plain", want: "plain"},
		{in: `a\b`, want: `a\\b`},
		{in: `a;b,c"d:e`, want: `a\;b\,c\"d\:e`},
		{in: `\;,":`, want: `\\\;\,\"\:`},
	}

	for _, tc := range tests {
		if got := EscapeWifiQRValue(tc.in); got != tc.want {
			t.Errorf("EscapeWifiQRValue(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestFormatWifiQRPayload(t *testing.T) {
	t.Parallel()
	got := FormatWifiQRPayload(`Office:5G;Guest`, `p@ss\w,rd"1`)
	want := `WIFI:T:WPA;S:Office\:5G\;Guest;P:p@ss\\w\,rd\"1;;`
	if got != want {
		t.Fatalf("FormatWifiQRPayload() = %q, want %q", got, want)
	}
}
