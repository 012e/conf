package defaultapps

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"conf/internal/domain"
	"conf/internal/registry"
)

var (
	_ domain.DefaultApps        = (*mimeappsBackend)(nil)
	_ domain.DefaultAppsManager = (*mimeappsBackend)(nil)
)

// MimeappsFactory returns the registry factory for the pure-Go XDG mimeapps.list backend.
func MimeappsFactory() registry.Factory[domain.DefaultApps] {
	return mimeappsFactoryWithEnv(defaultXDGEnv())
}

func mimeappsFactoryWithEnv(env xdgEnv) registry.Factory[domain.DefaultApps] {
	return registry.Factory[domain.DefaultApps]{
		Name:     "mimeapps",
		Priority: 100,
		Probe: func() registry.ProbeResult {
			cfgHome, err := env.configHome()
			if err != nil {
				return registry.Fail("cannot resolve XDG config directory: " + err.Error())
			}
			if err := checkConfigDirWritable(cfgHome); err != nil {
				return registry.Fail(err.Error())
			}
			target := filepath.Join(cfgHome, "mimeapps.list")
			if info, err := os.Stat(target); err == nil && info.IsDir() {
				return registry.Fail(fmt.Sprintf("%s is a directory, not a file", target))
			}
			return registry.OK(target)
		},
		New: func() (domain.DefaultApps, error) {
			return &mimeappsBackend{env: env}, nil
		},
	}
}

func checkConfigDirWritable(dir string) error {
	cur := filepath.Clean(dir)
	for {
		info, err := os.Stat(cur)
		if err == nil {
			if !info.IsDir() {
				return fmt.Errorf("XDG config path %s is not a directory", cur)
			}
			if info.Mode().Perm()&0o200 == 0 {
				return fmt.Errorf("XDG config directory %s is not writable", cur)
			}
			return nil
		}
		if !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("stat XDG config directory %s: %w", cur, err)
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return fmt.Errorf("cannot locate existing ancestor for %s", dir)
		}
		cur = parent
	}
}

type mimeappsBackend struct {
	env xdgEnv
}

type mimeappsCandidate struct {
	path            string
	desktopSpecific bool
	inConfigHome    bool
}

func (b *mimeappsBackend) lookupCandidates(desktop string) ([]mimeappsCandidate, error) {
	de := strings.ToLower(strings.TrimSpace(desktop))
	if de != "" && (strings.ContainsAny(de, "/\\") || de == "." || de == "..") {
		return nil, fmt.Errorf("invalid desktop name %q", desktop)
	}

	var desktops []string
	if de != "" {
		desktops = []string{de}
	} else {
		desktops = b.env.currentDesktops()
	}

	var out []mimeappsCandidate
	seen := make(map[string]bool)
	addDir := func(dir string, inConfigHome bool) {
		if dir == "" {
			return
		}
		for _, d := range desktops {
			p := filepath.Join(dir, d+"-mimeapps.list")
			if !seen[p] {
				seen[p] = true
				out = append(out, mimeappsCandidate{
					path:            p,
					desktopSpecific: true,
					inConfigHome:    inConfigHome,
				})
			}
		}
		p := filepath.Join(dir, "mimeapps.list")
		if !seen[p] {
			seen[p] = true
			out = append(out, mimeappsCandidate{
				path:            p,
				desktopSpecific: false,
				inConfigHome:    inConfigHome,
			})
		}
	}

	// 1. $XDG_CONFIG_HOME
	if cfgHome, err := b.env.configHome(); err == nil {
		addDir(cfgHome, true)
	}
	// 2. $XDG_CONFIG_DIRS
	for _, d := range b.env.configDirs() {
		addDir(d, false)
	}
	// 3. $XDG_DATA_HOME/applications
	if dataHome, err := b.env.dataHome(); err == nil {
		addDir(filepath.Join(dataHome, "applications"), false)
	}
	// 4. $XDG_DATA_DIRS/applications
	for _, d := range b.env.dataDirs() {
		addDir(filepath.Join(d, "applications"), false)
	}
	return out, nil
}

func (b *mimeappsBackend) GetDefault(mimeType, desktop string) (domain.MimeDefault, error) {
	mt := strings.TrimSpace(mimeType)
	if mt == "" {
		return domain.MimeDefault{}, errors.New("mime type must not be empty")
	}
	de := strings.ToLower(strings.TrimSpace(desktop))

	candidates, err := b.lookupCandidates(de)
	if err != nil {
		return domain.MimeDefault{}, err
	}

	installedMap, installedList, err := scanDesktopApps(b.env)
	if err != nil {
		return domain.MimeDefault{}, err
	}

	type missingDefault struct {
		ids  []string
		cand mimeappsCandidate
	}
	type assocCandidate struct {
		id     string
		source string
	}

	var firstMissing *missingDefault
	removed := make(map[string]bool)
	var added []assocCandidate

	for _, cand := range candidates {
		f, err := readMimeappsFile(cand.path)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			return domain.MimeDefault{}, fmt.Errorf("read %s: %w", cand.path, err)
		}

		if ids := f.defaults[mt]; len(ids) > 0 {
			for i, id := range ids {
				if app, ok := installedMap[id]; ok {
					appCopy := app
					res := domain.MimeDefault{
						MimeType: mt,
						Default:  &appCopy,
						Source:   cand.path,
					}
					if i+1 < len(ids) {
						res.Fallbacks = append([]string(nil), ids[i+1:]...)
					}
					if de == "" && cand.inConfigHome && cand.desktopSpecific {
						res.ShadowedBy = cand.path
					}
					return res, nil
				}
			}
			if firstMissing == nil {
				idsCopy := append([]string(nil), ids...)
				firstMissing = &missingDefault{ids: idsCopy, cand: cand}
			}
		}

		for _, id := range f.added[mt] {
			if !removed[id] {
				added = append(added, assocCandidate{id: id, source: cand.path})
			}
		}
		for _, id := range f.removed[mt] {
			removed[id] = true
		}
	}

	// If an explicit [Default Applications] entry existed but none of its targets are installed,
	// report the broken default so the caller/user can see it.
	if firstMissing != nil && len(firstMissing.ids) > 0 {
		id := firstMissing.ids[0]
		res := domain.MimeDefault{
			MimeType: mt,
			Default: &domain.DesktopApp{
				ID:        id,
				Name:      id,
				Installed: false,
			},
			Source: firstMissing.cand.path,
		}
		if len(firstMissing.ids) > 1 {
			res.Fallbacks = append([]string(nil), firstMissing.ids[1:]...)
		}
		if de == "" && firstMissing.cand.inConfigHome && firstMissing.cand.desktopSpecific {
			res.ShadowedBy = firstMissing.cand.path
		}
		return res, nil
	}

	// Fallback: [Added Associations] -> mimeinfo.cache -> installed .desktop entries advertising mt,
	// excluding entries in [Removed Associations].
	var fallbackApps []assocCandidate
	seenFallback := make(map[string]bool)
	addFallback := func(id, source string) {
		if removed[id] || seenFallback[id] {
			return
		}
		if _, ok := installedMap[id]; !ok {
			return
		}
		seenFallback[id] = true
		fallbackApps = append(fallbackApps, assocCandidate{id: id, source: source})
	}

	for _, a := range added {
		addFallback(a.id, a.source)
	}
	for _, entry := range readMimeinfoCache(b.env, mt) {
		addFallback(entry.desktopID, entry.source)
	}
	for _, app := range installedList {
		for _, advertised := range app.MimeTypes {
			if advertised == mt {
				addFallback(app.ID, app.Path)
				break
			}
		}
	}

	if len(fallbackApps) == 0 {
		return domain.MimeDefault{MimeType: mt}, nil
	}

	win := installedMap[fallbackApps[0].id]
	res := domain.MimeDefault{
		MimeType: mt,
		Default:  &win,
		Source:   fallbackApps[0].source,
	}
	if len(fallbackApps) > 1 {
		res.Fallbacks = make([]string, 0, len(fallbackApps)-1)
		for _, fb := range fallbackApps[1:] {
			res.Fallbacks = append(res.Fallbacks, fb.id)
		}
	}
	return res, nil
}

func (b *mimeappsBackend) SetDefault(mimeType string, desktopIDs []string, desktop string) error {
	mt := strings.TrimSpace(mimeType)
	if mt == "" {
		return errors.New("mime type must not be empty")
	}
	if strings.ContainsAny(mt, "=\r\n") {
		return fmt.Errorf("invalid mime type %q", mimeType)
	}

	cleanIDs, err := validateDesktopIDs(desktopIDs)
	if err != nil {
		return err
	}

	targetPath, err := b.env.mimeappsTargetPath(desktop)
	if err != nil {
		return err
	}

	f, err := readMimeappsFile(targetPath)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("read %s: %w", targetPath, err)
		}
		f = newMimeappsFile()
	}

	f.setDefault(mt, cleanIDs)
	return writeFileAtomic(targetPath, f.encode())
}

func (b *mimeappsBackend) ListConfigured(desktop string) ([]domain.MimeDefault, error) {
	de := strings.ToLower(strings.TrimSpace(desktop))
	targetPath, err := b.env.mimeappsTargetPath(de)
	if err != nil {
		return nil, err
	}

	f, err := readMimeappsFile(targetPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return []domain.MimeDefault{}, nil
		}
		return nil, fmt.Errorf("read %s: %w", targetPath, err)
	}

	installedMap, _, err := scanDesktopApps(b.env)
	if err != nil {
		return nil, err
	}

	// When listing the generic mimeapps.list, check if desktop-specific config files shadow entries.
	shadowByMime := make(map[string]string)
	if de == "" {
		if cfgHome, err := b.env.configHome(); err == nil {
			for _, curDE := range b.env.currentDesktops() {
				dePath := filepath.Join(cfgHome, curDE+"-mimeapps.list")
				deFile, err := readMimeappsFile(dePath)
				if err != nil {
					continue
				}
				for mt, ids := range deFile.defaults {
					if len(ids) > 0 {
						if _, exists := shadowByMime[mt]; !exists {
							shadowByMime[mt] = dePath
						}
					}
				}
			}
		}
	}

	out := make([]domain.MimeDefault, 0, len(f.defaults))
	for mt, ids := range f.defaults {
		if len(ids) == 0 {
			continue
		}
		entry := domain.MimeDefault{
			MimeType:   mt,
			Source:     targetPath,
			ShadowedBy: shadowByMime[mt],
		}
		foundInstalled := false
		for i, id := range ids {
			if app, ok := installedMap[id]; ok {
				appCopy := app
				entry.Default = &appCopy
				if i+1 < len(ids) {
					entry.Fallbacks = append([]string(nil), ids[i+1:]...)
				}
				foundInstalled = true
				break
			}
		}
		if !foundInstalled {
			entry.Default = &domain.DesktopApp{
				ID:        ids[0],
				Name:      ids[0],
				Installed: false,
			}
			if len(ids) > 1 {
				entry.Fallbacks = append([]string(nil), ids[1:]...)
			}
		}
		out = append(out, entry)
	}

	sort.Slice(out, func(i, j int) bool {
		return out[i].MimeType < out[j].MimeType
	})
	return out, nil
}

func (b *mimeappsBackend) UnsetDefault(mimeType, desktop string) (bool, error) {
	mt := strings.TrimSpace(mimeType)
	if mt == "" {
		return false, errors.New("mime type must not be empty")
	}

	targetPath, err := b.env.mimeappsTargetPath(desktop)
	if err != nil {
		return false, err
	}

	f, err := readMimeappsFile(targetPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return false, nil
		}
		return false, fmt.Errorf("read %s: %w", targetPath, err)
	}

	if !f.unsetDefault(mt) {
		return false, nil
	}
	if err := writeFileAtomic(targetPath, f.encode()); err != nil {
		return false, err
	}
	return true, nil
}

func (b *mimeappsBackend) ListInstalled() ([]domain.DesktopApp, error) {
	_, list, err := scanDesktopApps(b.env)
	return list, err
}

func (b *mimeappsBackend) MimeForExtension(ext string) (string, error) {
	return mimeForExtension(b.env, ext)
}

func (b *mimeappsBackend) KnownMimes(prefix string) ([]string, error) {
	return knownMimes(b.env, prefix)
}

func validateDesktopIDs(ids []string) ([]string, error) {
	if len(ids) == 0 {
		return nil, errors.New("at least one desktop application ID is required")
	}
	clean := make([]string, 0, len(ids))
	seen := make(map[string]bool, len(ids))
	for _, raw := range ids {
		id := strings.TrimSpace(raw)
		if id == "" {
			return nil, errors.New("desktop application ID must not be empty")
		}
		if strings.ContainsAny(id, ";\r\n") {
			return nil, fmt.Errorf("invalid desktop application ID %q", raw)
		}
		if !seen[id] {
			seen[id] = true
			clean = append(clean, id)
		}
	}
	return clean, nil
}
