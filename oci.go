package scroll

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/opencontainers/go-digest"
	v1 "github.com/opencontainers/image-spec/specs-go/v1"
	"oras.land/oras-go/v2"
	"oras.land/oras-go/v2/content"
	"oras.land/oras-go/v2/content/file"
	"oras.land/oras-go/v2/errdef"
)

type PackOptions struct {
	Annotations   map[string]string
	PreserveTimes bool
}

type ExtractOptions struct {
	SkipData bool
	Progress func(done, total int)
}

const modeKey = "gg.druid.file.mode"

type IntegrityError struct{ Path string }

func (e *IntegrityError) Error() string { return "content changed or corrupt: " + e.Path }
func (service) Pack(ctx context.Context, p *Plan, store content.Storage, o PackOptions) (v1.Descriptor, error) {
	if p != nil && !p.valid && p.Diagnostics.HasErrors() {
		return v1.Descriptor{}, p.Diagnostics.Err()
	}
	if p == nil || !p.valid {
		return v1.Descriptor{}, errors.New("a successful packaging plan is required")
	}
	var layers []v1.Descriptor
	for _, l := range p.selected {
		desc, err := packLayer(ctx, p.source, store, l, o.PreserveTimes)
		if err != nil {
			return v1.Descriptor{}, fmt.Errorf("pack %s: %w", l.Path, err)
		}
		layers = append(layers, desc)
	}
	annotations := map[string]string{v1.AnnotationCreated: "1970-01-01T00:00:00Z"}
	maps.Copy(annotations, p.annotations)
	maps.Copy(annotations, o.Annotations)
	return oras.PackManifest(ctx, store, oras.PackManifestVersion1_1, string(ArtifactTypeRuntimeRoot), oras.PackManifestOptions{Layers: layers, ManifestAnnotations: annotations})
}

func packLayer(ctx context.Context, src fs.FS, dst content.Storage, l Layer, preserveTimes bool) (v1.Descriptor, error) {
	var desc v1.Descriptor
	tmp, err := os.CreateTemp("", "scroll-blob-*")
	if err != nil {
		return desc, err
	}
	defer os.Remove(tmp.Name())
	defer tmp.Close()
	h := digest.SHA256.Digester()
	out := io.MultiWriter(tmp, h.Hash())
	root := l.Files[0]
	meta := map[string]string{v1.AnnotationTitle: l.Path, modeKey: strconv.FormatUint(uint64(root.Mode.Perm()), 8)}
	if l.Volume != "" {
		meta["gg.druid.scroll.volume"] = l.Volume
	}
	var tw *tar.Writer
	var gz *gzip.Writer
	plain := digest.SHA256.Digester()
	if root.Mode.IsDir() {
		gz = gzip.NewWriter(out)
		tw = tar.NewWriter(io.MultiWriter(gz, plain.Hash()))
		out = tw
	}
	for _, f := range l.Files {
		if err := ctx.Err(); err != nil {
			return desc, err
		}
		info, err := fs.Lstat(src, f.Path)
		if err != nil {
			return desc, err
		}
		if info.Mode() != f.Mode || f.Mode.IsRegular() && info.Size() != f.Size {
			return desc, &IntegrityError{f.Path}
		}
		if f.link != "" {
			if link, err := fs.ReadLink(src, f.Path); err != nil || link != f.link {
				return desc, &IntegrityError{f.Path}
			}
		}
		if tw != nil {
			header := &tar.Header{Name: f.Path, Mode: int64(f.Mode.Perm()), Size: f.Size, Typeflag: tar.TypeReg}
			if preserveTimes {
				header.ModTime = info.ModTime()
			}
			if f.Mode.IsDir() {
				header.Typeflag = tar.TypeDir
			}
			if f.link != "" {
				header.Typeflag = tar.TypeSymlink
				header.Linkname = f.link
			}
			if err := tw.WriteHeader(header); err != nil {
				return desc, err
			}
		}
		if f.Mode.IsRegular() {
			sum, err := fingerprint(src, f.Path, out)
			if err != nil {
				return desc, err
			}
			if sum != f.hash {
				return desc, &IntegrityError{f.Path}
			}
		}
	}
	if tw != nil {
		if err := tw.Close(); err != nil {
			return desc, err
		}
		if err := gz.Close(); err != nil {
			return desc, err
		}
		meta[file.AnnotationUnpack] = "true"
		meta[file.AnnotationDigest] = plain.Digest().String()
	}
	size, err := tmp.Seek(0, io.SeekCurrent)
	if err != nil {
		return desc, err
	}
	if _, err = tmp.Seek(0, 0); err != nil {
		return desc, err
	}
	desc = v1.Descriptor{MediaType: string(l.kind), Digest: h.Digest(), Size: size, Annotations: meta}
	err = dst.Push(ctx, desc, tmp)
	if errors.Is(err, errdef.ErrAlreadyExists) {
		err = nil
	}
	return desc, err
}

func title(d v1.Descriptor) string {
	if n := d.Annotations["org.opencontainers.image.path"]; n != "" {
		return n
	}
	return d.Annotations[v1.AnnotationTitle]
}

func manifestLayers(ctx context.Context, src content.ReadOnlyStorage, desc v1.Descriptor) ([]v1.Descriptor, error) {
	b, err := content.FetchAll(ctx, src, desc)
	if err != nil {
		return nil, err
	}
	var m v1.Manifest
	if err = json.Unmarshal(b, &m); err != nil {
		return nil, err
	}
	if m.Layers == nil {
		return nil, errors.New("missing OCI layers")
	}
	return m.Layers, nil
}

func (service) ReadFile(ctx context.Context, src content.ReadOnlyStorage, desc v1.Descriptor, n string) ([]byte, error) {
	n = strings.TrimPrefix(n, "./")
	if !safe(n) {
		return nil, fmt.Errorf("invalid artifact path %q", n)
	}
	layers, err := manifestLayers(ctx, src, desc)
	if err != nil {
		return nil, err
	}
	for _, l := range layers {
		if title(l) == n && l.Annotations[file.AnnotationUnpack] != "true" {
			return content.FetchAll(ctx, src, l)
		}
	}
	return nil, fmt.Errorf("%s not found: %w", n, fs.ErrNotExist)
}

func (service) Extract(ctx context.Context, src content.ReadOnlyStorage, desc v1.Descriptor, dir string, o ExtractOptions) error {
	layers, err := manifestLayers(ctx, src, desc)
	if err != nil {
		return err
	}
	if err = os.MkdirAll(dir, 0755); err != nil {
		return err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	for i, l := range layers {
		if o.SkipData && strings.TrimSuffix(l.MediaType, "+gzip") == string(ArtifactTypeScrollData) {
			continue
		}
		if err := extractLayer(ctx, src, root, l); err != nil {
			return fmt.Errorf("extract %s: %w", title(l), err)
		}
		if o.Progress != nil {
			o.Progress(i+1, len(layers))
		}
	}
	return nil
}

func extractLayer(ctx context.Context, src content.ReadOnlyStorage, root *os.Root, l v1.Descriptor) error {
	n := title(l)
	if !safe(n) || n == "." {
		return fmt.Errorf("invalid layer %q", n)
	}
	r, err := src.Fetch(ctx, l)
	if err != nil {
		return err
	}
	defer r.Close()
	tmp, err := os.CreateTemp("", "scroll-verify-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	defer tmp.Close()
	v := content.NewVerifyReader(r, l)
	if _, err = io.Copy(tmp, v); err != nil {
		return err
	}
	if err = v.Verify(); err != nil {
		return &IntegrityError{n}
	}
	if _, err = tmp.Seek(0, 0); err != nil {
		return err
	}
	if l.Annotations[file.AnnotationUnpack] != "true" {
		mode := uint64(0644)
		if raw := l.Annotations[modeKey]; raw != "" {
			mode, err = strconv.ParseUint(raw, 8, 32)
			if err != nil {
				return err
			}
		}
		return write(root, n, tmp, fs.FileMode(mode).Perm())
	}
	gz, err := gzip.NewReader(tmp)
	if err != nil {
		return err
	}
	defer gz.Close()
	h := digest.SHA256.Digester()
	stream := io.TeeReader(gz, h.Hash())
	tr := tar.NewReader(stream)
	for {
		header, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
		name := strings.TrimSuffix(header.Name, "/")
		if !safe(name) || !within(n, name) {
			return fmt.Errorf("unsafe archive entry %q", name)
		}
		mode := header.FileInfo().Mode().Perm()
		switch header.Typeflag {
		case tar.TypeDir:
			err = root.MkdirAll(name, mode|0700)
		case tar.TypeReg:
			err = write(root, name, tr, mode)
		case tar.TypeSymlink:
			target := header.Linkname
			if path.IsAbs(target) || strings.ContainsAny(target, "\\:") || !within(n, path.Join(path.Dir(name), target)) {
				return fmt.Errorf("unsafe link %q", name)
			}
			err = root.Symlink(filepath.FromSlash(target), name)
		default:
			return fmt.Errorf("unsupported archive entry %q", name)
		}
		if err != nil {
			return err
		}
	}
	if _, err = io.Copy(io.Discard, stream); err != nil {
		return err
	}
	if expected := l.Annotations[file.AnnotationDigest]; expected != "" && expected != h.Digest().String() {
		return &IntegrityError{n}
	}
	return nil
}

func write(root *os.Root, n string, r io.Reader, mode fs.FileMode) error {
	if err := root.MkdirAll(path.Dir(n), 0755); err != nil {
		return err
	}
	f, err := root.OpenFile(n, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
	if err != nil {
		return err
	}
	_, err = io.Copy(f, r)
	if err == nil {
		err = f.Chmod(mode)
	}
	return errors.Join(err, f.Close())
}
