package bluetooth

import (
	"os"
	"path/filepath"
	"slices"
	"strings"

	"conf/internal/domain"
)

const favoritesRelPath = "conf/bluetooth-favorites.txt"

// defaultFavoritesPath returns $XDG_DATA_HOME/conf/bluetooth-favorites.txt,
// falling back to $HOME/.local/share/conf/bluetooth-favorites.txt.
func defaultFavoritesPath() string {
	if xdg := strings.TrimSpace(os.Getenv("XDG_DATA_HOME")); xdg != "" {
		return filepath.Join(xdg, favoritesRelPath)
	}
	home := strings.TrimSpace(os.Getenv("HOME"))
	if home == "" {
		return ""
	}
	return filepath.Join(home, ".local", "share", favoritesRelPath)
}

// loadFavorites reads favorite MAC addresses (one per line) into an uppercase set.
func loadFavorites(path string) map[string]struct{} {
	favs := make(map[string]struct{})
	if path == "" {
		return favs
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return favs
	}
	for line := range strings.SplitSeq(string(data), "\n") {
		addr := strings.ToUpper(strings.TrimSpace(line))
		if addr == "" || strings.HasPrefix(addr, "#") {
			continue
		}
		favs[addr] = struct{}{}
	}
	return favs
}

// saveFavorites persists favorite MAC addresses sorted uppercase, one per line.
func saveFavorites(path string, favs map[string]struct{}) error {
	if path == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	addrs := make([]string, 0, len(favs))
	for addr := range favs {
		a := strings.ToUpper(strings.TrimSpace(addr))
		if a != "" {
			addrs = append(addrs, a)
		}
	}
	slices.Sort(addrs)
	var content string
	if len(addrs) > 0 {
		content = strings.Join(addrs, "\n") + "\n"
	}
	return os.WriteFile(path, []byte(content), 0o600)
}

func isFavorite(favs map[string]struct{}, address string) bool {
	if len(favs) == 0 {
		return false
	}
	_, ok := favs[strings.ToUpper(strings.TrimSpace(address))]
	return ok
}

// splitAndSortDevices partitions devices into paired and discovered lists with
// bluetui sorting:
//   - paired: favorites first, then address ascending.
//   - discovered: named devices first (sorted by alias ascending), then
//     unnamed/MAC-alias devices (sorted by address ascending).
func splitAndSortDevices(devices []deviceEntry, favs map[string]struct{}) (paired, discovered []deviceEntry) {
	for _, d := range devices {
		if d.Paired {
			paired = append(paired, d)
		} else {
			discovered = append(discovered, d)
		}
	}

	slices.SortFunc(paired, func(a, b deviceEntry) int {
		fa := isFavorite(favs, a.Address)
		fb := isFavorite(favs, b.Address)
		if fa != fb {
			if fa {
				return -1
			}
			return 1
		}
		if cmp := strings.Compare(strings.ToUpper(a.Address), strings.ToUpper(b.Address)); cmp != 0 {
			return cmp
		}
		return strings.Compare(a.adapter, b.adapter)
	})

	slices.SortFunc(discovered, func(a, b deviceEntry) int {
		na := a.Alias != "" && !domain.IsBluetoothMACAlias(a.Alias)
		nb := b.Alias != "" && !domain.IsBluetoothMACAlias(b.Alias)
		if na != nb {
			if na {
				return -1
			}
			return 1
		}
		if na {
			if cmp := strings.Compare(strings.ToLower(a.Alias), strings.ToLower(b.Alias)); cmp != 0 {
				return cmp
			}
		}
		if cmp := strings.Compare(strings.ToUpper(a.Address), strings.ToUpper(b.Address)); cmp != 0 {
			return cmp
		}
		return strings.Compare(a.adapter, b.adapter)
	})

	return paired, discovered
}
