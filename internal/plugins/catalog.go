package plugins

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	builtin "github.com/aethctl/tendril/plugins"
)

const MaxManifest = 64 << 10
const MaxContext = 96 << 10
const MaxPatch = 128 << 10

type Action struct {
	ID      string `json:"id"`
	Title   string `json:"title"`
	Context string `json:"context"`
	Result  string `json:"result"`
	Prompt  string `json:"prompt"`
}

type Manifest struct {
	API         int      `json:"api"`
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Version     string   `json:"version"`
	Description string   `json:"description"`
	Author      string   `json:"author"`
	Provider    string   `json:"provider"`
	Actions     []Action `json:"actions"`
	Digest      string   `json:"-"`
	Local       bool     `json:"-"`
}

var ident = regexp.MustCompile(`^[a-z][a-z0-9-]{0,47}$`)

func Parse(raw []byte) (Manifest, error) {
	var m Manifest
	if len(raw) > MaxManifest {
		return m, errors.New("plugin manifest is too large")
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if err := d.Decode(&m); err != nil {
		return m, err
	}
	if d.Decode(new(any)) != io.EOF {
		return m, errors.New("unexpected trailing manifest data")
	}
	if m.API != 1 || !ident.MatchString(m.ID) || m.Provider != "prowl" || len(m.Actions) == 0 || len(m.Actions) > 12 {
		return m, errors.New("unsupported plugin manifest or provider")
	}
	if strings.TrimSpace(m.Name) == "" || len(m.Name) > 80 || len(m.Version) == 0 || len(m.Version) > 40 || len(m.Description) > 1000 || len(m.Author) > 100 {
		return m, errors.New("invalid plugin metadata")
	}
	seen := map[string]bool{}
	for _, a := range m.Actions {
		if !ident.MatchString(a.ID) || seen[a.ID] || strings.TrimSpace(a.Title) == "" || len(a.Title) > 80 || strings.TrimSpace(a.Prompt) == "" || len(a.Prompt) > 8192 {
			return m, errors.New("invalid or duplicate plugin action")
		}
		if (a.Context != "pull" && a.Context != "conflict") || (a.Result != "text" && a.Result != "patch") {
			return m, errors.New("unsupported action context or result")
		}
		seen[a.ID] = true
	}
	sum := sha256.Sum256(raw)
	m.Digest = hex.EncodeToString(sum[:])
	return m, nil
}

func ReadManifest(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > MaxManifest {
		return nil, errors.New("manifest must be a small regular file")
	}
	return io.ReadAll(io.LimitReader(f, MaxManifest+1))
}

func Load(dir string) ([]Manifest, []string) {
	var out []Manifest
	var problems []string
	seen := map[string]bool{}
	add := func(raw []byte, local bool, source string) {
		m, err := Parse(raw)
		if err != nil {
			problems = append(problems, source+": "+err.Error())
			return
		}
		if local && source != m.ID+".json" {
			problems = append(problems, source+": filename must match plugin ID")
			return
		}
		if !local && source != m.ID+"/plugin.json" {
			problems = append(problems, source+": directory must match plugin ID")
			return
		}
		if seen[m.ID] {
			problems = append(problems, source+": duplicate plugin ID")
			return
		}
		seen[m.ID] = true
		m.Local = local
		out = append(out, m)
	}
	paths, _ := fs.Glob(builtin.Catalog, "*/plugin.json")
	for _, p := range paths {
		raw, e := builtin.Catalog.ReadFile(p)
		if e == nil {
			add(raw, false, p)
		}
	}
	entries, err := os.ReadDir(dir)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		problems = append(problems, err.Error())
	}
	for _, e := range entries {
		if e.IsDir() || e.Type()&os.ModeSymlink != 0 || filepath.Ext(e.Name()) != ".json" {
			continue
		}
		raw, err := ReadManifest(filepath.Join(dir, e.Name()))
		if err != nil {
			problems = append(problems, e.Name()+": "+err.Error())
			continue
		}
		add(raw, true, e.Name())
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, problems
}

func Enabled(m Manifest, approved map[string]string) bool {
	return m.Digest != "" && approved[m.ID] == m.Digest
}

func ValidateInstall(raw []byte, existing []Manifest) (Manifest, error) {
	m, err := Parse(raw)
	if err != nil {
		return m, err
	}
	for _, p := range existing {
		if p.ID == m.ID {
			return m, fmt.Errorf("plugin %s already exists; remove it before replacing it", m.ID)
		}
	}
	return m, nil
}
