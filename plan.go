package scroll

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"path"
	"reflect"
	"regexp"
	"slices"
	"strings"

	v1 "github.com/opencontainers/image-spec/specs-go/v1"
)

var localeFile = regexp.MustCompile(`^[a-z]{2}-[A-Z]{2}\.md$`)

type PackageMode string

const (
	Release  PackageMode = "release"
	Snapshot PackageMode = "snapshot"
	Category PackageMode = "category"
)

type PlanOptions struct {
	Strict                  bool
	Mode                    PackageMode
	IncludeMeta             bool
	PreserveReleaseManifest bool
}

type File struct {
	Path string
	Size int64
	Mode fs.FileMode
	hash [32]byte
	link string
}

type Layer struct {
	Volume, Path string
	Files        []File
	Size         int64
	kind         ArtifactType
}

type Plan struct {
	Layers      []Layer
	Diagnostics Diagnostics
	TotalBytes  int64
	FileCount   int
	source      fs.FS
	selected    []Layer
	annotations map[string]string
	valid       bool
}

func (p *Plan) Includes(name string) bool {
	for _, l := range p.selected {
		for _, f := range l.Files {
			if f.Path == name {
				return true
			}
		}
	}
	return false
}

func (p *Plan) issue(level Severity, code, name, message, hint string) {
	p.Diagnostics = append(p.Diagnostics, Diagnostic{level, code, name, message, hint})
}

func (s service) Plan(ctx context.Context, d *Definition, src fs.FS, o PlanOptions) (*Plan, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if src == nil {
		return nil, errors.New("source filesystem required")
	}
	p := &Plan{source: src}
	if o.Mode == "" {
		o.Mode = Release
	}
	if o.Mode == Category {
		entries, err := fs.ReadDir(src, ".")
		if err != nil {
			return nil, err
		}
		for _, e := range entries {
			if !localeFile.MatchString(e.Name()) {
				continue
			}
			info, err := e.Info()
			if err != nil {
				return nil, err
			}
			if info.Mode().IsRegular() && info.Size() > 0 {
				if err = p.add(ctx, e.Name(), "", ArtifactTypeScrollMeta); err != nil {
					return nil, err
				}
			}
		}
		if len(p.selected) == 0 {
			p.issue(Error, "missing_metadata", ".", "no files matching locale pattern", "Include a non-empty en-US.md or another locale.")
		}
		p.valid = !p.Diagnostics.HasErrors()
		return p, nil
	}
	if o.Mode != Release && o.Mode != Snapshot {
		return nil, fmt.Errorf("unknown mode %q", o.Mode)
	}
	if o.Mode == Release && o.PreserveReleaseManifest {
		return nil, errors.New("only snapshots can preserve the release manifest")
	}
	for _, n := range []string{"annotations.json", "scroll.yaml", "manifest.json", "data"} {
		if info, err := fs.Lstat(src, n); err == nil && info.Mode()&fs.ModeSymlink != 0 {
			return nil, fmt.Errorf("unexpected link at %q", n)
		}
	}
	if o.Mode == Release {
		raw, err := fs.ReadFile(src, "scroll.yaml")
		if err != nil {
			return nil, err
		}
		onDisk, err := s.Parse(raw)
		if err != nil {
			return nil, err
		}
		if !reflect.DeepEqual(onDisk, d) {
			return nil, fmt.Errorf("scroll.yaml differs from the definition being packaged")
		}
		p.Diagnostics = s.Validate(d)
		if p.Diagnostics.HasErrors() {
			return p, nil
		}
	}
	entries, err := fs.ReadDir(src, ".")
	if err != nil {
		return nil, err
	}
	for _, e := range entries {
		n := e.Name()
		switch n {
		case "annotations.json":
			b, err := fs.ReadFile(src, n)
			if err != nil {
				return nil, err
			}
			if err = json.Unmarshal(b, &p.annotations); err != nil {
				return nil, err
			}
			continue
		case "manifest.json":
			if !o.PreserveReleaseManifest {
				continue
			}
		case "data":
			continue
		default:
			if _, ok := scrollFiles[n]; !ok {
				level := Warning
				if o.Strict {
					level = Error
				}
				p.issue(level, "unknown_root", n, "unrecognized Scroll entry", "Move application files under data/<volume>.")
				continue
			}
		}
		kind := ArtifactTypeScrollFs
		if n == ".meta" && o.IncludeMeta {
			kind = ArtifactTypeScrollMeta
		}
		if err := p.add(ctx, n, "", kind); err != nil {
			return nil, err
		}
	}
	if !p.Includes("scroll.yaml") {
		p.issue(Error, "missing_definition", "scroll.yaml", "missing definition", "Include scroll.yaml.")
	}
	if o.Mode == Snapshot {
		if o.PreserveReleaseManifest {
			b, err := fs.ReadFile(src, "manifest.json")
			var desc v1.Descriptor
			if err != nil || json.Unmarshal(b, &desc) != nil || desc.Digest == "" {
				return nil, errors.New("preserve-release-manifest requires a valid manifest.json")
			}
		}
		err = p.add(ctx, "data", "", ArtifactTypeScrollData)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return nil, err
		}
	} else if d.Volumes == nil {
		if err := p.volume(ctx, "", d.Chunks); err != nil {
			return nil, err
		}
	} else {
		dirs, err := fs.ReadDir(src, "data")
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return nil, err
		}
		for _, dir := range dirs {
			if _, ok := d.Volumes[dir.Name()]; !dir.IsDir() || !ok {
				p.issue(Error, "undeclared_volume", "data/"+dir.Name(), "data must be under a declared volume", "Declare the volume or remove its files.")
			}
		}
		for _, n := range slices.Sorted(maps.Keys(d.Volumes)) {
			if err := p.volume(ctx, n, d.Volumes[n].Chunks); err != nil {
				return nil, err
			}
		}
	}
	p.valid = !p.Diagnostics.HasErrors()
	return p, nil
}

func (p *Plan) volume(ctx context.Context, name string, chunks []*Chunks) error {
	root := path.Join("data", name)
	if info, err := fs.Lstat(p.source, root); err == nil && !info.IsDir() {
		return fmt.Errorf("expected directory at %s", root)
	}
	if chunks == nil {
		before := len(p.selected)
		err := p.add(ctx, root, name, ArtifactTypeScrollData)
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		if len(p.selected) > before {
			p.issue(Warning, "implicit_volume", root, "including the entire volume in one layer", "Set chunks: [] to exclude this volume or select explicit paths.")
		}
		return nil
	}
	sub, err := fs.Sub(p.source, root)
	if err != nil {
		return err
	}
	var paths []string
	var expand func(string, []*Chunks) error
	expand = func(parent string, nodes []*Chunks) error {
		for _, c := range nodes {
			if c == nil || !safe(c.Path) {
				return fmt.Errorf("invalid chunk path in %s", parent)
			}
			pattern := path.Join(parent, c.Path)
			matches, err := fs.Glob(sub, pattern)
			if err != nil {
				return err
			}
			if len(matches) == 0 {
				p.issue(Warning, "missing_chunk", path.Join(root, pattern), "declared chunk is missing", "Check the path if this file is required at startup.")
			}
			for _, m := range matches {
				if len(c.Chunks) == 0 {
					paths = append(paths, m)
					continue
				}
				start := len(paths)
				if err := expand(m, c.Chunks); err != nil {
					return err
				}
				children := paths[start:]
				items, err := fs.ReadDir(sub, m)
				if err != nil {
					return err
				}
				for _, item := range items {
					n := path.Join(m, item.Name())
					if !slices.ContainsFunc(children, func(child string) bool { return within(n, child) }) {
						paths = append(paths, n)
					}
				}
			}
		}
		return nil
	}
	if err := expand(".", chunks); err != nil {
		p.issue(Error, "invalid_chunk", root, err.Error(), "Use relative POSIX paths.")
		return nil
	}
	slices.Sort(paths)
	for i, n := range paths {
		for parent := path.Dir(n); parent != "."; parent = path.Dir(parent) {
			info, err := fs.Lstat(sub, parent)
			if err != nil {
				return err
			}
			if !info.IsDir() {
				return fmt.Errorf("not a directory: %s", parent)
			}
		}
		for _, other := range paths[:i] {
			if within(other, n) {
				p.issue(Error, "overlap", root, "overlapping chunks "+other+" and "+n, "Select disjoint paths.")
				return nil
			}
		}
		if err := p.add(ctx, path.Join(root, n), name, ArtifactTypeScrollData); err != nil {
			return err
		}
	}
	return nil
}

func safe(n string) bool         { return fs.ValidPath(n) && !strings.ContainsAny(n, "\\:\x00") }
func within(base, n string) bool { return base == "." || n == base || strings.HasPrefix(n, base+"/") }
func fingerprint(src fs.FS, n string, w io.Writer) ([32]byte, error) {
	var sum [32]byte
	f, err := src.Open(n)
	if err != nil {
		return sum, err
	}
	defer f.Close()
	h := sha256.New()
	_, err = io.Copy(io.MultiWriter(w, h), f)
	copy(sum[:], h.Sum(nil))
	return sum, err
}

func (p *Plan) add(ctx context.Context, n, volume string, kind ArtifactType) error {
	l := Layer{Path: n, Volume: volume, kind: kind}
	err := fs.WalkDir(p.source, n, func(file string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if !safe(file) {
			return fmt.Errorf("invalid path %q", file)
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		f := File{Path: file, Mode: info.Mode()}
		switch {
		case d.IsDir():
		case f.Mode.IsRegular():
			f.Size = info.Size()
			f.hash, err = fingerprint(p.source, file, io.Discard)
			if err != nil {
				return err
			}
			l.Size += f.Size
			p.FileCount++
			base := strings.ToLower(path.Base(file))
			if strings.HasPrefix(base, ".env") || strings.HasSuffix(base, ".pem") || strings.HasSuffix(base, ".key") || base == "id_rsa" {
				p.issue(Warning, "sensitive_file", file, "potentially sensitive file included", "Review before publishing.")
			}
		case f.Mode&fs.ModeSymlink != 0:
			target, err := fs.ReadLink(p.source, file)
			if err != nil {
				return err
			}
			if file == n || path.IsAbs(target) || strings.ContainsAny(target, "\\:") || !within(n, path.Join(path.Dir(file), target)) {
				return fmt.Errorf("link %q escapes layer", file)
			}
			f.link = target
		default:
			return fmt.Errorf("unsupported file %q", file)
		}
		l.Files = append(l.Files, f)
		return nil
	})
	if err != nil {
		return err
	}
	if len(l.Files) == 1 && l.Files[0].Mode.IsDir() && kind == ArtifactTypeScrollData {
		return nil
	}
	p.TotalBytes += l.Size
	p.selected = append(p.selected, l)
	l.Files = slices.Clone(l.Files)
	p.Layers = append(p.Layers, l)
	return nil
}
