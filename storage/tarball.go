package storage

import (
	"archive/tar"
	"compress/gzip"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// WriteTarGz writes the contents of dir as a gzipped bbl state tarball to
// output. Entry names are relative to dir, which is the layout that bbl and
// older versions of this resource expect.
func WriteTarGz(dir string, output io.Writer) error {
	gzipWriter := gzip.NewWriter(output)
	tarWriter := tar.NewWriter(gzipWriter)

	err := filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}

		name, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}
		if name == "." {
			return nil
		}

		info, err := entry.Info()
		if err != nil {
			return err
		}

		var linkTarget string
		switch {
		case info.Mode().IsRegular(), info.IsDir():
		case info.Mode()&fs.ModeSymlink != 0:
			linkTarget, err = os.Readlink(path)
			if err != nil {
				return err
			}
		default:
			return fmt.Errorf("%s: unsupported file type %s", name, info.Mode().Type())
		}

		header, err := tar.FileInfoHeader(info, linkTarget)
		if err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
		header.Name = filepath.ToSlash(name)
		if info.IsDir() {
			header.Name += "/"
		}

		if err := tarWriter.WriteHeader(header); err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}

		if !info.Mode().IsRegular() {
			return nil
		}

		file, err := os.Open(path)
		if err != nil {
			return err
		}
		defer file.Close() //nolint:errcheck

		_, err = io.Copy(tarWriter, file)
		return err
	})
	if err != nil {
		return err
	}

	if err := tarWriter.Close(); err != nil {
		return err
	}
	return gzipWriter.Close()
}

// ExtractTarGz extracts a gzipped bbl state tarball into dir, creating dir if
// needed. All file system access happens through an os.Root, so entries can not
// write outside of dir, not even by way of symbolic or hard links.
func ExtractTarGz(input io.Reader, dir string) error {
	if err := os.MkdirAll(dir, os.ModePerm); err != nil {
		return err
	}

	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close() //nolint:errcheck

	gzipReader, err := gzip.NewReader(input)
	if err != nil {
		return err
	}
	defer gzipReader.Close() //nolint:errcheck

	tarReader := tar.NewReader(gzipReader)
	for {
		header, err := tarReader.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}

		if err := extractEntry(root, tarReader, header); err != nil {
			return fmt.Errorf("%s: %w", header.Name, err)
		}
	}
}

func extractEntry(root *os.Root, tarReader *tar.Reader, header *tar.Header) error {
	name := filepath.Clean(filepath.FromSlash(header.Name))

	switch header.Typeflag {
	case tar.TypeXGlobalHeader:
		return nil // ignore the pax global header from git-generated tarballs
	case tar.TypeDir:
		return root.MkdirAll(name, 0o755)
	case tar.TypeReg:
		if err := root.MkdirAll(filepath.Dir(name), 0o755); err != nil {
			return err
		}
		file, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, os.FileMode(header.Mode).Perm())
		if err != nil {
			return err
		}
		if _, err := io.Copy(file, tarReader); err != nil {
			_ = file.Close()
			return err
		}
		return file.Close()
	case tar.TypeSymlink:
		// os.Root does not stop the creation of a link that points outside of the root,
		// so the target is checked relative to the location of the link. That is only
		// valid if no directory on the way to the link is itself a symbolic link.
		if filepath.IsAbs(header.Linkname) || strings.HasPrefix(header.Linkname, "/") ||
			!filepath.IsLocal(filepath.Join(filepath.Dir(name), header.Linkname)) {
			return fmt.Errorf("symbolic link target %q is outside of the destination", header.Linkname)
		}
		if err := root.MkdirAll(filepath.Dir(name), 0o755); err != nil {
			return err
		}
		if err := checkNoSymlinkInPath(root, filepath.Dir(name)); err != nil {
			return err
		}
		return root.Symlink(header.Linkname, name)
	case tar.TypeLink:
		if err := root.MkdirAll(filepath.Dir(name), 0o755); err != nil {
			return err
		}
		return root.Link(filepath.Clean(filepath.FromSlash(header.Linkname)), name)
	default:
		return fmt.Errorf("unsupported type flag %q", header.Typeflag)
	}
}

func checkNoSymlinkInPath(root *os.Root, dir string) error {
	if dir == "." {
		return nil
	}

	parts := strings.Split(dir, string(filepath.Separator))
	for i := range parts {
		path := filepath.Join(parts[:i+1]...)
		info, err := root.Lstat(path)
		if err != nil {
			return err
		}
		if info.Mode()&fs.ModeSymlink != 0 {
			return fmt.Errorf("parent directory %q is a symbolic link", path)
		}
	}
	return nil
}
