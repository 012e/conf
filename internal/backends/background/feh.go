package background

import (
	"errors"
	"fmt"
	"os"
	"strings"

	"conf/internal/domain"
	"conf/internal/execx"
	"conf/internal/registry"
)

const fehBackendName = "feh"

var (
	_ domain.Background         = (*fehBackend)(nil)
	_ domain.BackgroundRestorer = (*fehBackend)(nil)
)

// FehFactory returns the registry factory for setting X11 wallpapers via feh.
func FehFactory(r execx.Runner) registry.Factory[domain.Background] {
	return FehFactoryWithEnv(r, os.Getenv, os.UserHomeDir)
}

// FehFactoryWithEnv returns the feh background factory using custom env and home lookup functions.
func FehFactoryWithEnv(r execx.Runner, getenv func(string) string, homeFn func() (string, error)) registry.Factory[domain.Background] {
	env := normalizeEnv(getenv, homeFn)
	return registry.Factory[domain.Background]{
		Name:     fehBackendName,
		Priority: 90,
		Probe: func() registry.ProbeResult {
			if env.getenv(envDisplay) == "" {
				return registry.Fail("DISPLAY is unset (not in an X11 session)")
			}
			if ok, _ := execx.HasCommand(r, fehBackendName); !ok {
				return registry.Fail("feh not found in PATH")
			}
			return registry.OK("X11 session with feh")
		},
		New: func() (domain.Background, error) {
			return &fehBackend{r: r, env: env}, nil
		},
	}
}

type fehBackend struct {
	r   execx.Runner
	env bgEnv
}

func (b *fehBackend) GetBackground() (domain.BackgroundState, error) {
	if fehbg, err := b.env.fehbgPath(); err == nil {
		if data, err := os.ReadFile(fehbg); err == nil {
			if entries := ParseFehbg(string(data)); len(entries) > 0 {
				return domain.BackgroundState{
					Backend: fehBackendName,
					Entries: entries,
					Source:  fehbg,
				}, nil
			}
		}
	}

	statePath, err := b.env.stateFilePath()
	if err == nil {
		if st, err := loadStateFile(statePath); err == nil && len(st.Entries) > 0 {
			return domain.BackgroundState{
				Backend: fehBackendName,
				Entries: st.Entries,
				Source:  statePath,
			}, nil
		}
	}

	return domain.BackgroundState{
		Backend: fehBackendName,
		Entries: []domain.BackgroundEntry{},
	}, nil
}

func (b *fehBackend) SetBackground(opts domain.BackgroundSetOptions) (domain.BackgroundState, error) {
	if strings.TrimSpace(opts.Output) != "" {
		return domain.BackgroundState{}, fmt.Errorf("feh backend does not support per-output backgrounds (try --backend xwallpaper)")
	}

	if opts.Path == "" && opts.Color != "" {
		if err := applySolidColorX11(b.r, opts.Color); err != nil {
			return domain.BackgroundState{}, err
		}
		entry := domain.BackgroundEntry{Color: opts.Color}
		source := ""
		if opts.Save {
			if statePath, err := b.env.stateFilePath(); err == nil {
				if err := saveStateEntry(statePath, fehBackendName, entry); err != nil {
					return domain.BackgroundState{}, err
				}
				source = statePath
			}
		}
		return domain.BackgroundState{
			Backend: fehBackendName,
			Entries: []domain.BackgroundEntry{entry},
			Source:  source,
		}, nil
	}

	if opts.Path == "" {
		return domain.BackgroundState{}, errors.New("invalid argument: specify an image path or --bg-color")
	}

	mode := opts.Mode
	if mode == "" {
		mode = domain.BackgroundModeFill
	}
	args, err := fehArgsForMode(mode)
	if err != nil {
		return domain.BackgroundState{}, err
	}
	if opts.Color != "" {
		args = append(args, "--image-bg", opts.Color)
	}
	if !opts.Save {
		args = append(args, "--no-fehbg")
	}
	args = append(args, opts.Path)

	if _, err := b.r.Run(fehBackendName, args...); err != nil {
		return domain.BackgroundState{}, err
	}

	entry := domain.BackgroundEntry{
		Path:  opts.Path,
		Color: opts.Color,
		Mode:  mode,
	}
	source := ""
	if opts.Save {
		if fehbg, err := b.env.fehbgPath(); err == nil {
			source = fehbg
		}
		if statePath, err := b.env.stateFilePath(); err == nil {
			if err := saveStateEntry(statePath, fehBackendName, entry); err != nil {
				return domain.BackgroundState{}, err
			}
		}
	}
	return domain.BackgroundState{
		Backend: fehBackendName,
		Entries: []domain.BackgroundEntry{entry},
		Source:  source,
	}, nil
}

func (b *fehBackend) RestoreBackground() (domain.BackgroundState, error) {
	if fehbg, err := b.env.fehbgPath(); err == nil {
		if data, err := os.ReadFile(fehbg); err == nil {
			if entries := ParseFehbg(string(data)); len(entries) > 0 {
				e := entries[0]
				st, err := b.SetBackground(domain.BackgroundSetOptions{
					Path:  e.Path,
					Color: e.Color,
					Mode:  e.Mode,
					Save:  false,
				})
				if err != nil {
					return domain.BackgroundState{}, err
				}
				st.Source = fehbg
				return st, nil
			}
		}
	}

	statePath, err := b.env.stateFilePath()
	if err != nil {
		return domain.BackgroundState{}, err
	}
	ps, err := loadStateFile(statePath)
	if err != nil || len(ps.Entries) == 0 {
		return domain.BackgroundState{}, errors.New("no saved background found to restore")
	}
	e := ps.Entries[0]
	st, err := b.SetBackground(domain.BackgroundSetOptions{
		Path:  e.Path,
		Color: e.Color,
		Mode:  e.Mode,
		Save:  false,
	})
	if err != nil {
		return domain.BackgroundState{}, err
	}
	st.Source = statePath
	return st, nil
}

func fehArgsForMode(mode domain.BackgroundMode) ([]string, error) {
	switch mode {
	case domain.BackgroundModeFill:
		return []string{"--bg-fill"}, nil
	case domain.BackgroundModeFit:
		return []string{"--bg-max"}, nil
	case domain.BackgroundModeStretch:
		return []string{"--bg-scale"}, nil
	case domain.BackgroundModeCenter:
		return []string{"--bg-center"}, nil
	case domain.BackgroundModeTile:
		return []string{"--bg-tile"}, nil
	case domain.BackgroundModeSpan:
		return []string{"--no-xinerama", "--bg-fill"}, nil
	default:
		return nil, fmt.Errorf("invalid argument: unknown background mode %q", mode)
	}
}

// ParseFehbg extracts background entries from a ~/.fehbg shell script.
func ParseFehbg(content string) []domain.BackgroundEntry {
	for _, line := range strings.Split(content, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		tokens := splitShellTokens(line)
		if len(tokens) == 0 || (tokens[0] != "feh" && !strings.HasSuffix(tokens[0], "/feh")) {
			continue
		}

		var (
			mode       domain.BackgroundMode
			noXinerama bool
			color      string
			paths      []string
		)
		for i := 1; i < len(tokens); i++ {
			tok := tokens[i]
			switch tok {
			case "--bg-fill":
				mode = domain.BackgroundModeFill
			case "--bg-max":
				mode = domain.BackgroundModeFit
			case "--bg-scale":
				mode = domain.BackgroundModeStretch
			case "--bg-center":
				mode = domain.BackgroundModeCenter
			case "--bg-tile":
				mode = domain.BackgroundModeTile
			case "--no-xinerama":
				noXinerama = true
			case "--no-fehbg":
				// ignore
			case "--image-bg":
				if i+1 < len(tokens) {
					i++
					color = tokens[i]
				}
			default:
				if strings.HasPrefix(tok, "--image-bg=") {
					color = strings.TrimPrefix(tok, "--image-bg=")
				} else if !strings.HasPrefix(tok, "-") {
					paths = append(paths, tok)
				}
			}
		}
		if noXinerama && mode == domain.BackgroundModeFill {
			mode = domain.BackgroundModeSpan
		}
		if len(paths) == 0 {
			continue
		}
		entries := make([]domain.BackgroundEntry, 0, len(paths))
		for _, p := range paths {
			entries = append(entries, domain.BackgroundEntry{
				Path:  p,
				Color: color,
				Mode:  mode,
			})
		}
		return entries
	}
	return nil
}

func splitShellTokens(line string) []string {
	var tokens []string
	var cur strings.Builder
	inSingle := false
	inDouble := false
	hasToken := false

	for i := 0; i < len(line); i++ {
		c := line[i]
		if inSingle {
			if c == '\'' {
				inSingle = false
			} else {
				cur.WriteByte(c)
			}
			continue
		}
		if inDouble {
			if c == '"' {
				inDouble = false
			} else if c == '\\' && i+1 < len(line) {
				i++
				cur.WriteByte(line[i])
			} else {
				cur.WriteByte(c)
			}
			continue
		}
		switch c {
		case '\'':
			inSingle = true
			hasToken = true
		case '"':
			inDouble = true
			hasToken = true
		case '\\':
			if i+1 < len(line) {
				i++
				cur.WriteByte(line[i])
				hasToken = true
			}
		case ' ', '\t':
			if hasToken {
				tokens = append(tokens, cur.String())
				cur.Reset()
				hasToken = false
			}
		default:
			cur.WriteByte(c)
			hasToken = true
		}
	}
	if hasToken {
		tokens = append(tokens, cur.String())
	}
	return tokens
}
