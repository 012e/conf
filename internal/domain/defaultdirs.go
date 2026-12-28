package domain

// Canonical XDG user directory keys defined by xdg-user-dirs.
const (
	UserDirDesktop     = "DESKTOP"
	UserDirDownload    = "DOWNLOAD"
	UserDirTemplates   = "TEMPLATES"
	UserDirPublicShare = "PUBLICSHARE"
	UserDirDocuments   = "DOCUMENTS"
	UserDirMusic       = "MUSIC"
	UserDirPictures    = "PICTURES"
	UserDirVideos      = "VIDEOS"
)

var standardUserDirKeys = []string{
	UserDirDesktop,
	UserDirDownload,
	UserDirTemplates,
	UserDirPublicShare,
	UserDirDocuments,
	UserDirMusic,
	UserDirPictures,
	UserDirVideos,
}

// StandardUserDirKeys returns a fresh copy of the 8 canonical XDG user directory keys
// in standard freedesktop order.
func StandardUserDirKeys() []string {
	out := make([]string, len(standardUserDirKeys))
	copy(out, standardUserDirKeys)
	return out
}

// UserDir describes a resolved XDG user directory entry.
type UserDir struct {
	Key      string `json:"key"`
	Path     string `json:"path"`
	Raw      string `json:"raw,omitempty"`
	Exists   bool   `json:"exists"`
	Disabled bool   `json:"disabled,omitempty"`
	Source   string `json:"source,omitempty"`
}

// DefaultDirs is implemented by all default-directories backends (user-dirs, xdg-user-dirs).
type DefaultDirs interface {
	List() ([]UserDir, error)
	Get(key string) (UserDir, error)
	Set(key, path string) error
}

// DefaultDirsManager is an optional interface implemented by full-fidelity backends (user-dirs).
type DefaultDirsManager interface {
	Unset(key string) (bool, error)
	ConfiguredKeys() ([]string, error)
}
