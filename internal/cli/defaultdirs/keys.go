package defaultdirs

import (
	"fmt"
	"strings"

	"conf/internal/cli"
	"conf/internal/config"
	"conf/internal/domain"
)

type dirSpec struct {
	Name        string
	Key         string
	Description string
	Aliases     []string
}

var builtInDirs = []dirSpec{
	{
		Name:        "desktop",
		Key:         domain.UserDirDesktop,
		Description: "Desktop directory (XDG_DESKTOP_DIR)",
		Aliases:     []string{"xdg_desktop_dir"},
	},
	{
		Name:        "download",
		Key:         domain.UserDirDownload,
		Description: "Downloads directory (XDG_DOWNLOAD_DIR)",
		Aliases:     []string{"downloads", "dl", "xdg_download_dir"},
	},
	{
		Name:        "templates",
		Key:         domain.UserDirTemplates,
		Description: "Templates directory (XDG_TEMPLATES_DIR)",
		Aliases:     []string{"template", "xdg_templates_dir"},
	},
	{
		Name:        "publicshare",
		Key:         domain.UserDirPublicShare,
		Description: "Public share directory (XDG_PUBLICSHARE_DIR)",
		Aliases:     []string{"public", "pub", "xdg_publicshare_dir"},
	},
	{
		Name:        "documents",
		Key:         domain.UserDirDocuments,
		Description: "Documents directory (XDG_DOCUMENTS_DIR)",
		Aliases:     []string{"document", "docs", "doc", "xdg_documents_dir"},
	},
	{
		Name:        "music",
		Key:         domain.UserDirMusic,
		Description: "Music directory (XDG_MUSIC_DIR)",
		Aliases:     []string{"audio", "xdg_music_dir"},
	},
	{
		Name:        "pictures",
		Key:         domain.UserDirPictures,
		Description: "Pictures directory (XDG_PICTURES_DIR)",
		Aliases:     []string{"picture", "pics", "pic", "images", "xdg_pictures_dir"},
	},
	{
		Name:        "videos",
		Key:         domain.UserDirVideos,
		Description: "Videos directory (XDG_VIDEOS_DIR)",
		Aliases:     []string{"video", "vids", "vid", "movies", "xdg_videos_dir"},
	},
}

func validDirNames() string {
	names := make([]string, len(builtInDirs))
	for i, d := range builtInDirs {
		names[i] = d.Name
	}
	return strings.Join(names, ", ")
}

func resolveDirKey(env *cli.Env, raw string) (dirSpec, error) {
	q := strings.TrimSpace(raw)
	if env != nil {
		q = strings.TrimSpace(env.ResolveAlias(config.AliasDefaultDirs, q))
	}
	lower := strings.ToLower(q)
	for _, spec := range builtInDirs {
		if lower == spec.Name || lower == strings.ToLower(spec.Key) {
			return spec, nil
		}
		for _, alias := range spec.Aliases {
			if lower == alias {
				return spec, nil
			}
		}
	}
	return dirSpec{}, fmt.Errorf("unknown user directory %q (available: %s)", raw, validDirNames())
}

func specForKey(key string) dirSpec {
	upper := strings.ToUpper(strings.TrimSpace(key))
	for _, spec := range builtInDirs {
		if spec.Key == upper {
			return spec
		}
	}
	return dirSpec{
		Name: strings.ToLower(upper),
		Key:  upper,
	}
}
