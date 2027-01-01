package idle_test

import (
	"os"
	"path/filepath"
	"testing"

	"conf/internal/backends/idle"
	"conf/internal/domain"
	"conf/internal/registry"
)

func cosmicIdleTestEnv(t *testing.T, current string) (func(string) string, string) {
	t.Helper()
	home := t.TempDir()
	env := map[string]string{"HOME": home, "XDG_DATA_DIRS": t.TempDir(), "XDG_CURRENT_DESKTOP": current}
	return func(k string) string { return env[k] }, filepath.Join(home, ".config/cosmic/com.system76.CosmicIdle/v1")
}

func cosmicIdleTestDiffers(a, b domain.IdleTimeouts) bool {
	return a.Backend != b.Backend || a.ACSec != b.ACSec || a.BatterySec != b.BatterySec
}

func TestCosmicIdle(t *testing.T) {
	t.Parallel()
	sec := func(n int) *int { return &n }
	tests := []struct {
		name    string
		factory func(func(string) string) (registry.Factory[domain.IdleTimer], error)
		update  domain.IdleTimeoutUpdate
		before  domain.IdleTimeouts
		after   domain.IdleTimeouts
		files   map[string]string
		wantErr bool
	}{
		{
			name:   "screen off",
			update: domain.IdleTimeoutUpdate{ACSec: sec(60), BatterySec: sec(60)},
			before: domain.IdleTimeouts{ACSec: 900, BatterySec: 900},
			after:  domain.IdleTimeouts{ACSec: 60, BatterySec: 60},
			files:  map[string]string{"screen_off_time": "Some(60000)"},
		},
		{
			name:   "screen off never",
			update: domain.IdleTimeoutUpdate{ACSec: sec(0), BatterySec: sec(0)},
			before: domain.IdleTimeouts{ACSec: 900, BatterySec: 900},
			files:  map[string]string{"screen_off_time": "None"},
		},
		{
			name:    "screen off per source",
			update:  domain.IdleTimeoutUpdate{ACSec: sec(60)},
			before:  domain.IdleTimeouts{ACSec: 900, BatterySec: 900},
			wantErr: true,
		},
		{
			name:   "sleep on battery",
			update: domain.IdleTimeoutUpdate{BatterySec: sec(120)},
			before: domain.IdleTimeouts{ACSec: 1800, BatterySec: 900},
			after:  domain.IdleTimeouts{ACSec: 1800, BatterySec: 120},
			files:  map[string]string{"suspend_on_battery_time": "Some(120000)"},
		},
		{
			name:    "sleep too long",
			update:  domain.IdleTimeoutUpdate{ACSec: sec(60), BatterySec: sec(5_000_000)},
			before:  domain.IdleTimeouts{ACSec: 1800, BatterySec: 900},
			wantErr: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			getenv, dir := cosmicIdleTestEnv(t, "COSMIC")
			factory := idle.CosmicScreenOffFactory(getenv)
			if tt.before.ACSec != tt.before.BatterySec {
				factory = idle.CosmicSleepFactory(getenv)
			}
			if res := factory.Probe(); !res.OK {
				t.Fatalf("Probe = %+v", res)
			}
			b, err := factory.New()
			if err != nil {
				t.Fatal(err)
			}
			tt.before.Backend, tt.after.Backend = "cosmic", "cosmic"
			if got, err := b.Status(); err != nil || cosmicIdleTestDiffers(got, tt.before) {
				t.Fatalf("Status = %+v, %v", got, err)
			}
			got, err := b.SetTimeouts(tt.update)
			if (err != nil) != tt.wantErr {
				t.Fatalf("SetTimeouts error = %v", err)
			}
			if !tt.wantErr && cosmicIdleTestDiffers(got, tt.after) {
				t.Errorf("SetTimeouts = %+v", got)
			}
			entries, _ := os.ReadDir(dir)
			if len(entries) != len(tt.files) {
				t.Errorf("wrote %d files", len(entries))
			}
			for name, want := range tt.files {
				data, err := os.ReadFile(filepath.Join(dir, name))
				if err != nil || string(data) != want {
					t.Errorf("%s = %q, %v", name, data, err)
				}
			}
		})
	}
}

func TestCosmicIdleProbeAndBadValue(t *testing.T) {
	t.Parallel()
	getenv, dir := cosmicIdleTestEnv(t, "GNOME")
	if res := idle.CosmicSleepFactory(getenv).Probe(); res.Kind != registry.KindNotApplicable {
		t.Errorf("Probe = %+v", res)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "screen_off_time"), []byte("soon"), 0o644); err != nil {
		t.Fatal(err)
	}
	b, _ := idle.CosmicScreenOffFactory(getenv).New()
	if _, err := b.Status(); err == nil {
		t.Error("Status accepted a bad value")
	}
}
