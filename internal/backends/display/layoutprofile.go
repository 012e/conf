package display

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"

	"conf/internal/domain"
)

// layoutFile lives next to autorandr's config and setup files, which are never touched.
const (
	layoutFile = "layout.json"
	optPrimary = "primary"
)

type savedScreen struct {
	Monitor monitorID            `json:"monitor"`
	Screen  domain.DisplayScreen `json:"screen"`
}

type layoutProfile struct {
	name    string
	Screens []savedScreen `json:"screens"`
}

func layoutProfileNames(profiles []layoutProfile) []string {
	names := make([]string, len(profiles))
	for i, p := range profiles {
		names[i] = p.name
	}
	return names
}

func loadLayoutProfile(dir, name string) (layoutProfile, error) {
	if err := ValidateProfileName(name); err != nil {
		return layoutProfile{}, err
	}
	pdir := filepath.Join(dir, name)
	data, err := os.ReadFile(filepath.Join(pdir, layoutFile))
	if errors.Is(err, os.ErrNotExist) {
		return layoutProfile{}, profileNotFoundError{name: name}
	}
	if err != nil {
		return layoutProfile{}, err
	}
	p := layoutProfile{name: name}
	if target, err := os.Readlink(pdir); err == nil {
		p.name = filepath.Base(target)
	}
	if err := json.Unmarshal(data, &p); err != nil {
		return layoutProfile{}, fmt.Errorf("profile %q: %w", name, err)
	}
	return p, nil
}

func loadLayoutProfiles(dir string) ([]layoutProfile, error) {
	entries, err := os.ReadDir(dir) // sorted by name
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var profiles []layoutProfile
	for _, e := range entries {
		if !e.IsDir() { // also skips symlinked aliases
			continue
		}
		p, err := loadLayoutProfile(dir, e.Name())
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		profiles = append(profiles, p)
	}
	return profiles, nil
}

func saveLayoutProfile(dir, name string, st displayState, force bool) error {
	if err := ValidateProfileName(name); err != nil {
		return err
	}
	var p layoutProfile
	for _, m := range st.monitors {
		if !m.lidClosed {
			p.Screens = append(p.Screens, savedScreen{Monitor: m.id, Screen: m.screen})
		}
	}
	if !slices.ContainsFunc(p.Screens, func(s savedScreen) bool { return s.Screen.Enabled }) {
		return errors.New("no enabled monitor to save")
	}
	data, err := json.MarshalIndent(p, "", "  ")
	if err != nil {
		return err
	}
	pdir := filepath.Join(dir, name)
	if err := os.MkdirAll(pdir, 0o755); err != nil {
		return err
	}
	path := filepath.Join(pdir, layoutFile)
	if _, err := os.Stat(path); err == nil && !force {
		return fmt.Errorf("profile %q already exists (pass --force to overwrite)", name)
	} else if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return os.WriteFile(path, append(data, '\n'), 0o644)
}

func removeLayoutProfile(dir, name string) error {
	if err := ValidateProfileName(name); err != nil {
		return err
	}
	pdir := filepath.Join(dir, name)
	path := filepath.Join(pdir, layoutFile)
	if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
		return profileNotFoundError{name: name}
	} else if err != nil {
		return err
	}
	// An alias is removed by itself; the profile it points to stays.
	if fi, err := os.Lstat(pdir); err != nil || fi.Mode()&os.ModeSymlink != 0 {
		return cmp.Or(err, os.Remove(pdir))
	}
	if err := os.Remove(path); err != nil {
		return err
	}
	rest, err := os.ReadDir(pdir)
	if err != nil || len(rest) > 0 {
		return err
	}
	return os.Remove(pdir)
}

func sameMonitor(a, b monitorID) bool {
	if a.EDID != "" && b.EDID != "" {
		return a.EDID == b.EDID
	}
	return a == b
}

// assign pairs each saved screen with a connected monitor (-1 for none): same monitor on
// the same connector first, then the same monitor elsewhere and, with byName, same connector.
func (p layoutProfile) assign(monitors []monitor, byName bool) []int {
	assigned := make([]int, len(p.Screens))
	for i := range assigned {
		assigned[i] = -1
	}
	used := make([]bool, len(monitors))
	pass := func(fits func(savedScreen, monitor) bool) {
		for i, s := range p.Screens {
			for j, m := range monitors {
				if assigned[i] < 0 && !used[j] && !m.lidClosed && fits(s, m) {
					assigned[i], used[j] = j, true
				}
			}
		}
	}
	sameName := func(s savedScreen, m monitor) bool { return s.Screen.Name == m.screen.Name }
	pass(func(s savedScreen, m monitor) bool { return sameName(s, m) && sameMonitor(s.Monitor, m.id) })
	pass(func(s savedScreen, m monitor) bool {
		// Without any identity only the connector name says which monitor it is.
		return s.Monitor != monitorID{} && sameMonitor(s.Monitor, m.id)
	})
	if byName {
		pass(sameName)
	}
	return assigned
}

// matchLayoutProfiles returns the profiles saved for exactly the connected monitors,
// those with the most unchanged connector names first.
func matchLayoutProfiles(st displayState, profiles []layoutProfile) []layoutProfile {
	connected := len(st.screens())
	var matched []layoutProfile
	renamed := map[string]int{}
	for _, p := range profiles {
		assigned := p.assign(st.monitors, false)
		if len(assigned) != connected || slices.Contains(assigned, -1) {
			continue
		}
		for i, j := range assigned {
			if p.Screens[i].Screen.Name != st.monitors[j].screen.Name {
				renamed[p.name]++
			}
		}
		matched = append(matched, p)
	}
	slices.SortStableFunc(matched, func(a, b layoutProfile) int { return cmp.Compare(renamed[a.name], renamed[b.name]) })
	return matched
}

// profileTargets turns a profile into targets. Monitors the profile does not list are
// disabled. Skip takes the names mode, rate, pos, rotate, scale and primary; other
// xrandr properties do not exist here and are ignored.
func (st displayState) profileTargets(p layoutProfile, skip []string) ([]target, error) {
	assigned := p.assign(st.monitors, true)
	screens := make([]domain.DisplayScreen, len(st.monitors))
	for i, m := range st.monitors {
		screens[i] = m.screen
		screens[i].Enabled = false
	}
	for i, saved := range p.Screens {
		j := assigned[i]
		if j < 0 {
			if saved.Screen.Enabled {
				return nil, fmt.Errorf("monitor for output %q is not connected", saved.Screen.Name)
			}
			continue
		}
		cur, s := st.monitors[j].screen, saved.Screen
		s.Name = cur.Name
		for _, name := range skip {
			switch name {
			case "mode":
				s.Width, s.Height = cur.Width, cur.Height
			case "rate":
				s.Refresh = ""
			case "pos":
				s.X, s.Y = cur.X, cur.Y
			case "rotate":
				s.Rotate = cur.Rotate
			case "scale":
				s.Scale = cur.Scale
			case optPrimary:
				s.Primary = cur.Primary
			}
		}
		screens[j] = s
	}
	return st.targets(screens)
}
