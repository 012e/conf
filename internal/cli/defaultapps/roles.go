package defaultapps

import "strings"

// Role defines a built-in user-friendly role mapped to one or more MIME types.
type Role struct {
	Name  string
	Mimes []string
}

var builtInRoles = []Role{
	{
		Name: "browser",
		Mimes: []string{
			"x-scheme-handler/http",
			"x-scheme-handler/https",
			"text/html",
			"application/xhtml+xml",
		},
	},
	{
		Name:  "pdf",
		Mimes: []string{"application/pdf"},
	},
	{
		Name:  "files",
		Mimes: []string{"inode/directory"},
	},
	{
		Name:  "mail",
		Mimes: []string{"x-scheme-handler/mailto"},
	},
	{
		Name:  "text",
		Mimes: []string{"text/plain"},
	},
	{
		Name: "image",
		Mimes: []string{
			"image/png",
			"image/jpeg",
			"image/webp",
			"image/gif",
			"image/svg+xml",
			"image/bmp",
			"image/tiff",
			"image/avif",
		},
	},
	{
		Name: "video",
		Mimes: []string{
			"video/mp4",
			"video/x-matroska",
			"video/webm",
			"video/quicktime",
			"video/x-msvideo",
			"video/ogg",
		},
	},
	{
		Name: "audio",
		Mimes: []string{
			"audio/mpeg",
			"audio/flac",
			"audio/ogg",
			"audio/wav",
			"audio/aac",
			"audio/opus",
			"audio/mp4",
		},
	},
	{
		Name: "archive",
		Mimes: []string{
			"application/zip",
			"application/x-tar",
			"application/gzip",
			"application/x-xz",
			"application/zstd",
			"application/x-7z-compressed",
			"application/vnd.rar",
		},
	},
	{
		Name: "torrent",
		Mimes: []string{
			"application/x-bittorrent",
			"x-scheme-handler/magnet",
		},
	},
	{
		Name:  "calendar",
		Mimes: []string{"text/calendar"},
	},
}

func lookupRole(name string) (Role, bool) {
	q := strings.ToLower(strings.TrimSpace(name))
	for _, r := range builtInRoles {
		if r.Name == q {
			return r, true
		}
	}
	return Role{}, false
}

func roleNames() []string {
	out := make([]string, len(builtInRoles))
	for i, r := range builtInRoles {
		out[i] = r.Name
	}
	return out
}
