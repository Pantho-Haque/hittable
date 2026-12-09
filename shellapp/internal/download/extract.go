package download

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
)

// ExtractArchive unpacks a "zip" or "tar.gz" (any other kind) archive into
// dest, refusing any entry that would land outside it. File modes from the
// archive are kept.
func ExtractArchive(kind, src, dest string) error {
	if kind == "zip" {
		return extractZip(src, dest)
	}
	return extractTarGz(src, dest)
}

func extractTarGz(src, dest string) error {
	f, err := os.Open(src)
	if err != nil {
		return err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return err
	}
	defer gz.Close()

	tr := tar.NewReader(gz)
	for {
		h, err := tr.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		target, err := safePath(dest, h.Name)
		if err != nil {
			return err
		}
		switch h.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(target, 0o755); err != nil {
				return err
			}
		case tar.TypeReg:
			if err := writeEntry(target, tr, fs.FileMode(h.Mode).Perm()); err != nil {
				return err
			}
		case tar.TypeSymlink:
			// A symlink pointing out of the tree is the same escape as a "../"
			// path, just deferred. Skipped rather than fatal: release archives
			// use links for library versioning, and a dropped link is at worst
			// a missing alias the binary does not use.
			if !linkStaysInside(h.Name, h.Linkname) {
				continue
			}
			if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
				return err
			}
			_ = os.Remove(target)
			if err := os.Symlink(h.Linkname, target); err != nil {
				return err
			}
		default:
			// Devices, fifos and hard links have no business in a release
			// archive of binaries.
			continue
		}
	}
}

func extractZip(src, dest string) error {
	r, err := zip.OpenReader(src)
	if err != nil {
		return err
	}
	defer r.Close()

	for _, f := range r.File {
		target, err := safePath(dest, f.Name)
		if err != nil {
			return err
		}
		if f.FileInfo().IsDir() {
			if err := os.MkdirAll(target, 0o755); err != nil {
				return err
			}
			continue
		}
		rc, err := f.Open()
		if err != nil {
			return err
		}
		err = writeEntry(target, rc, f.Mode().Perm())
		rc.Close()
		if err != nil {
			return err
		}
	}
	return nil
}

func writeEntry(target string, src io.Reader, mode fs.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return err
	}
	if mode == 0 {
		mode = 0o644
	}
	out, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
	if err != nil {
		return err
	}
	// The archive was hash-verified before it got here, so its contents are
	// exactly the bytes we pinned — there is no decompression bomb to defend
	// against that the hash has not already ruled out.
	if _, err := io.Copy(out, src); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

// safePath resolves an archive entry against dest and refuses anything that
// would land outside it. filepath.IsLocal is the whole check: it rejects
// absolute paths, any path that climbs out with "..", and on Windows the
// reserved device names, which is more than a prefix comparison catches.
func safePath(dest, name string) (string, error) {
	clean := filepath.Clean(filepath.FromSlash(name))
	clean = strings.TrimSuffix(clean, string(os.PathSeparator))
	if clean == "" || clean == "." {
		return "", fmt.Errorf("%w: %q", ErrUnsafeArchive, name)
	}
	if !filepath.IsLocal(clean) {
		return "", fmt.Errorf("%w: %q", ErrUnsafeArchive, name)
	}
	return filepath.Join(dest, clean), nil
}

// linkStaysInside reports whether a symlink's target, resolved relative to the
// link's own directory, remains inside the extraction root.
func linkStaysInside(entry, link string) bool {
	if link == "" || path.IsAbs(link) || filepath.IsAbs(link) {
		return false
	}
	resolved := path.Join(path.Dir(filepath.ToSlash(entry)), filepath.ToSlash(link))
	return filepath.IsLocal(filepath.FromSlash(resolved))
}
