//go:build unix

package storage_test

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/cloudfoundry/bbl-state-resource/storage"
)

var fuzzTypeflags = []byte{tar.TypeReg, tar.TypeDir, tar.TypeSymlink, tar.TypeLink}

// FuzzExtractTarGz extracts tarballs with arbitrary entry names, link targets
// and types, and checks that nothing outside of the destination is created or
// modified and that no symbolic link inside the destination points outside of it.
func FuzzExtractTarGz(f *testing.F) {
	seeds := [][6]string{
		{"bbl-state.json", "", "r", "vars/bbl-vars.yml", "", "r"},
		{"../evil", "", "r", "/tmp/evil", "", "r"},
		{"link", "../outside", "s", "link/secret", "", "r"},
		{"link", "/", "s", "hardlink", "../outside/secret", "h"},
		{"x", ".", "s", "x/z", "../outside", "s"},
		{"a/b", "../..", "s", "a/b/secret", "", "r"},
		{"d", "", "d", "d/../../outside/secret", "", "r"},
		{"h", "../outside/secret", "h", "x", "h", "s"},
	}
	for _, s := range seeds {
		f.Add(s[0], s[1], typeIndex(s[2]), s[3], s[4], typeIndex(s[5]), []byte("evil"))
	}

	f.Fuzz(func(t *testing.T, name1, link1 string, type1 uint8, name2, link2 string, type2 uint8, content []byte) {
		parent := t.TempDir()
		dest := filepath.Join(parent, "dest")
		outside := filepath.Join(parent, "outside")
		secret := filepath.Join(outside, "secret")
		if err := os.Mkdir(outside, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(secret, []byte("secret"), 0o600); err != nil {
			t.Fatal(err)
		}

		tarball, ok := fuzzTarball(content, [2]string{name1, name2}, [2]string{link1, link2}, [2]uint8{type1, type2})
		if !ok {
			t.Skip()
		}

		_ = storage.ExtractTarGz(bytes.NewReader(tarball), dest)

		parentEntries, err := os.ReadDir(parent)
		if err != nil {
			t.Fatal(err)
		}
		for _, entry := range parentEntries {
			if entry.Name() != "dest" && entry.Name() != "outside" {
				t.Fatalf("created %q outside of the destination", entry.Name())
			}
		}

		outsideEntries, err := os.ReadDir(outside)
		if err != nil {
			t.Fatal(err)
		}
		if len(outsideEntries) != 1 {
			t.Fatalf("created files in a directory outside of the destination: %v", outsideEntries)
		}
		if data, err := os.ReadFile(secret); err != nil || string(data) != "secret" {
			t.Fatalf("modified a file outside of the destination: %q, %v", data, err)
		}
		info, err := os.Stat(secret)
		if err != nil {
			t.Fatal(err)
		}
		if links := info.Sys().(*syscall.Stat_t).Nlink; links != 1 {
			t.Fatalf("created a hard link to a file outside of the destination (%d links)", links)
		}

		// WalkDir does not follow symbolic links, so every directory it visits is a
		// real directory and a link target can be resolved from the link's location.
		_ = filepath.WalkDir(dest, func(path string, entry os.DirEntry, err error) error {
			if err != nil || entry.Type()&os.ModeSymlink == 0 {
				return nil
			}
			target, err := os.Readlink(path)
			if err != nil {
				t.Fatal(err)
			}
			resolved := target
			if !filepath.IsAbs(target) {
				resolved = filepath.Join(filepath.Dir(path), target)
			}
			if rel, err := filepath.Rel(dest, resolved); err != nil || !filepath.IsLocal(rel) && rel != "." {
				t.Fatalf("symbolic link %s points outside of the destination: %q", path, target)
			}
			return nil
		})
	})
}

func typeIndex(kind string) uint8 {
	return uint8(strings.Index("rdsh", kind))
}

func fuzzTarball(content []byte, names, links [2]string, types [2]uint8) ([]byte, bool) {
	buffer := &bytes.Buffer{}
	gzipWriter := gzip.NewWriter(buffer)
	tarWriter := tar.NewWriter(gzipWriter)
	for i := range names {
		header := &tar.Header{
			Name:     names[i],
			Linkname: links[i],
			Typeflag: fuzzTypeflags[int(types[i])%len(fuzzTypeflags)],
			Mode:     0o644,
		}
		if header.Typeflag == tar.TypeReg {
			header.Size = int64(len(content))
		}
		if err := tarWriter.WriteHeader(header); err != nil {
			return nil, false
		}
		if header.Typeflag == tar.TypeReg {
			if _, err := tarWriter.Write(content); err != nil {
				return nil, false
			}
		}
	}
	if err := tarWriter.Close(); err != nil {
		return nil, false
	}
	if err := gzipWriter.Close(); err != nil {
		return nil, false
	}
	return buffer.Bytes(), true
}
