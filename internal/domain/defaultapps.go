package domain

// DesktopApp describes an installed or referenced XDG desktop entry.
type DesktopApp struct {
	ID        string   `json:"id"`
	Name      string   `json:"name"`
	Comment   string   `json:"comment,omitempty"`
	Exec      string   `json:"exec,omitempty"`
	TryExec   string   `json:"try_exec,omitempty"`
	MimeTypes []string `json:"mime_types,omitempty"`
	NoDisplay bool     `json:"no_display,omitempty"`
	Terminal  bool     `json:"terminal,omitempty"`
	Path      string   `json:"path,omitempty"`
	Installed bool     `json:"installed"`
}

// MimeDefault describes the resolved default application for a single MIME type.
type MimeDefault struct {
	MimeType   string      `json:"mime_type"`
	Default    *DesktopApp `json:"default,omitempty"`
	Fallbacks  []string    `json:"fallbacks,omitempty"`
	Source     string      `json:"source,omitempty"`
	ShadowedBy string      `json:"shadowed_by,omitempty"`
}

// DefaultApps is implemented by all default-applications backends (mimeapps, xdg-mime).
type DefaultApps interface {
	GetDefault(mimeType, desktop string) (MimeDefault, error)
	SetDefault(mimeType string, desktopIDs []string, desktop string) error
	ListInstalled() ([]DesktopApp, error)
	MimeForExtension(ext string) (string, error)
	KnownMimes(prefix string) ([]string, error)
}

// DefaultAppsManager is an optional interface implemented by full-fidelity backends (mimeapps).
type DefaultAppsManager interface {
	ListConfigured(desktop string) ([]MimeDefault, error)
	UnsetDefault(mimeType, desktop string) (bool, error)
}
