package notify_test

import (
	"errors"
	"strconv"
	"testing"
	"time"

	"conf/internal/backends/notify"
	"conf/internal/tools/dde/ddetest"
)

func TestDeepin(t *testing.T) {
	t.Parallel()
	// Do Not Disturb on, scheduled for the night.
	settings := []any{true, false, true, "22:00", "07:00"}
	bus := &ddetest.Bus{OnCall: func(_, method string, args []string) (any, error) {
		switch method {
		case "GetSystemInfo":
			i, err := strconv.Atoi(args[1])
			return map[string]any{"type": "v", "data": settings[i]}, err
		case "SetSystemInfo":
			i, err := strconv.Atoi(args[1])
			settings[i] = args[3] == "true"
			return nil, err
		}
		return nil, errors.New("unknown method")
	}}
	now := time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)
	f := notify.DeepinFactoryWithEnv(bus, func(string) string { return "DDE" }, func() time.Time { return now })
	if res := f.Probe(); !res.OK {
		t.Fatalf("Probe = %+v", res)
	}
	b, err := f.New()
	if err != nil {
		t.Fatal(err)
	}
	if st, err := b.Status(); err != nil || st.Paused {
		t.Fatalf("outside the schedule = %+v, %v", st, err)
	}
	now = now.Add(11 * time.Hour)
	if st, err := b.Status(); err != nil || !st.Paused {
		t.Fatalf("inside the schedule = %+v, %v", st, err)
	}
	now = now.Add(-11 * time.Hour)
	if paused, err := b.SetPaused("on"); err != nil || !paused || settings[2] != false {
		t.Fatalf("pause = %v, %v, %v", paused, err, settings)
	}
	if paused, err := b.SetPaused("toggle"); err != nil || paused || settings[0] != false {
		t.Fatalf("resume = %v, %v", paused, err)
	}
	if b.CloseAll() == nil {
		t.Error("CloseAll ignored the error")
	}
}
