package defaultapps

import (
	"errors"
	"fmt"
	"strings"

	"conf/internal/domain"
	"conf/internal/execx"
	"conf/internal/registry"
)

const xdgMimeBackendName = "xdg-mime"

var _ domain.DefaultApps = (*xdgMimeBackend)(nil)

// XdgMimeFactory returns the registry factory for the xdg-mime fallback backend.
func XdgMimeFactory(r execx.Runner) registry.Factory[domain.DefaultApps] {
	return xdgMimeFactoryWithEnv(r, defaultXDGEnv())
}

func xdgMimeFactoryWithEnv(r execx.Runner, env xdgEnv) registry.Factory[domain.DefaultApps] {
	return registry.Factory[domain.DefaultApps]{
		Name:     xdgMimeBackendName,
		Priority: 50,
		Probe: func() registry.ProbeResult {
			ok, path := execx.HasCommand(r, xdgMimeBackendName)
			if !ok {
				return registry.Fail("xdg-mime not found in PATH")
			}
			return registry.OK("xdg-mime at " + path)
		},
		New: func() (domain.DefaultApps, error) {
			return &xdgMimeBackend{
				r:   r,
				env: env,
			}, nil
		},
	}
}

type xdgMimeBackend struct {
	r   execx.Runner
	env xdgEnv
}

func (b *xdgMimeBackend) GetDefault(mimeType, desktop string) (domain.MimeDefault, error) {
	mt := strings.TrimSpace(mimeType)
	if mt == "" {
		return domain.MimeDefault{}, errors.New("mime type must not be empty")
	}
	if strings.TrimSpace(desktop) != "" {
		return domain.MimeDefault{}, errors.New("xdg-mime backend does not support --desktop; use --backend mimeapps")
	}

	out, err := b.r.Run(xdgMimeBackendName, "query", "default", mt)
	if err != nil {
		return domain.MimeDefault{}, err
	}
	id := strings.TrimSpace(out)
	if id == "" {
		return domain.MimeDefault{MimeType: mt}, nil
	}

	installedMap, _, err := scanDesktopApps(b.env)
	if err != nil {
		return domain.MimeDefault{}, err
	}
	if app, ok := installedMap[id]; ok {
		appCopy := app
		return domain.MimeDefault{
			MimeType: mt,
			Default:  &appCopy,
			Source:   xdgMimeBackendName,
		}, nil
	}
	return domain.MimeDefault{
		MimeType: mt,
		Default: &domain.DesktopApp{
			ID:        id,
			Name:      id,
			Installed: false,
		},
		Source: xdgMimeBackendName,
	}, nil
}

func (b *xdgMimeBackend) SetDefault(mimeType string, desktopIDs []string, desktop string) error {
	mt := strings.TrimSpace(mimeType)
	if mt == "" {
		return errors.New("mime type must not be empty")
	}
	if strings.TrimSpace(desktop) != "" {
		return errors.New("xdg-mime backend does not support --desktop; use --backend mimeapps")
	}
	cleanIDs, err := validateDesktopIDs(desktopIDs)
	if err != nil {
		return err
	}
	if len(cleanIDs) != 1 {
		return fmt.Errorf("xdg-mime backend only supports a single default application (got %d); use --backend mimeapps for fallback lists", len(cleanIDs))
	}
	_, err = b.r.Run(xdgMimeBackendName, "default", cleanIDs[0], mt)
	return err
}

func (b *xdgMimeBackend) ListInstalled() ([]domain.DesktopApp, error) {
	_, list, err := scanDesktopApps(b.env)
	return list, err
}

func (b *xdgMimeBackend) MimeForExtension(ext string) (string, error) {
	return mimeForExtension(b.env, ext)
}

func (b *xdgMimeBackend) KnownMimes(prefix string) ([]string, error) {
	return knownMimes(b.env, prefix)
}
