package storage_test

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"io"
	"os"
	"path/filepath"

	"github.com/cloudfoundry/bbl-state-resource/storage"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("tarball", func() {
	var tempDir, source, dest string

	type entry struct {
		header  *tar.Header
		content string
	}

	buildTarball := func(entries ...entry) *bytes.Buffer {
		buffer := &bytes.Buffer{}
		gzipWriter := gzip.NewWriter(buffer)
		tarWriter := tar.NewWriter(gzipWriter)
		for _, e := range entries {
			e.header.Size = int64(len(e.content))
			Expect(tarWriter.WriteHeader(e.header)).To(Succeed())
			_, err := tarWriter.Write([]byte(e.content))
			Expect(err).NotTo(HaveOccurred())
		}
		Expect(tarWriter.Close()).To(Succeed())
		Expect(gzipWriter.Close()).To(Succeed())
		return buffer
	}

	entryNames := func(data []byte) []string {
		gzipReader, err := gzip.NewReader(bytes.NewReader(data))
		Expect(err).NotTo(HaveOccurred())
		tarReader := tar.NewReader(gzipReader)
		var names []string
		for {
			header, err := tarReader.Next()
			if err == io.EOF {
				return names
			}
			Expect(err).NotTo(HaveOccurred())
			names = append(names, header.Name)
		}
	}

	BeforeEach(func() {
		var err error
		tempDir, err = os.MkdirTemp("", "tarball")
		Expect(err).NotTo(HaveOccurred())
		DeferCleanup(os.RemoveAll, tempDir)

		source = filepath.Join(tempDir, "source")
		dest = filepath.Join(tempDir, "dest")
		Expect(os.MkdirAll(filepath.Join(source, "vars"), 0o755)).To(Succeed())
		Expect(os.MkdirAll(dest, 0o755)).To(Succeed())
		Expect(os.WriteFile(filepath.Join(source, "bbl-state.json"), []byte(`{"version": 14}`), 0o644)).To(Succeed())
		Expect(os.WriteFile(filepath.Join(source, "vars", "director-vars-store.yml"), []byte("secret: value"), 0o600)).To(Succeed())
		Expect(os.Symlink("director-vars-store.yml", filepath.Join(source, "vars", "link"))).To(Succeed())
	})

	Describe("WriteTarGz", func() {
		It("writes the entries relative to the directory, without an entry for the directory itself", func() {
			buffer := &bytes.Buffer{}
			Expect(storage.WriteTarGz(source, buffer)).To(Succeed())

			Expect(entryNames(buffer.Bytes())).To(Equal([]string{
				"bbl-state.json",
				"vars/",
				"vars/director-vars-store.yml",
				"vars/link",
			}))
		})

		It("round trips through ExtractTarGz, keeping file modes and symbolic links", func() {
			buffer := &bytes.Buffer{}
			Expect(storage.WriteTarGz(source, buffer)).To(Succeed())
			Expect(storage.ExtractTarGz(buffer, dest)).To(Succeed())

			Expect(os.ReadFile(filepath.Join(dest, "bbl-state.json"))).To(Equal([]byte(`{"version": 14}`)))
			Expect(os.ReadFile(filepath.Join(dest, "vars", "director-vars-store.yml"))).To(Equal([]byte("secret: value")))

			info, err := os.Stat(filepath.Join(dest, "vars", "director-vars-store.yml"))
			Expect(err).NotTo(HaveOccurred())
			Expect(info.Mode().Perm()).To(Equal(os.FileMode(0o600)))

			Expect(os.Readlink(filepath.Join(dest, "vars", "link"))).To(Equal("director-vars-store.yml"))
		})

		It("writes the same entries when dir has a trailing separator", func() {
			buffer := &bytes.Buffer{}
			Expect(storage.WriteTarGz(source+string(filepath.Separator), buffer)).To(Succeed())

			Expect(entryNames(buffer.Bytes())).To(ContainElements("bbl-state.json", "vars/director-vars-store.yml"))
		})

		It("returns an error if the directory does not exist", func() {
			Expect(storage.WriteTarGz(filepath.Join(tempDir, "does-not-exist"), &bytes.Buffer{})).NotTo(Succeed())
		})
	})

	Describe("ExtractTarGz", func() {
		It("extracts tarballs with directory names that end in a slash", func() {
			tarball := buildTarball(
				entry{header: &tar.Header{Name: "vars/", Typeflag: tar.TypeDir, Mode: 0o755}},
				entry{header: &tar.Header{Name: "vars/bbl-vars.yml", Typeflag: tar.TypeReg, Mode: 0o644}, content: "vars"},
			)

			Expect(storage.ExtractTarGz(tarball, dest)).To(Succeed())

			Expect(os.ReadFile(filepath.Join(dest, "vars", "bbl-vars.yml"))).To(Equal([]byte("vars")))
		})

		It("extracts tarballs created with the tar command, which prefix entries with ./", func() {
			tarball := buildTarball(
				entry{header: &tar.Header{Name: "./", Typeflag: tar.TypeDir, Mode: 0o755}},
				entry{header: &tar.Header{Name: "./vars/", Typeflag: tar.TypeDir, Mode: 0o755}},
				entry{header: &tar.Header{Name: "./vars/director-vars-file.yml", Typeflag: tar.TypeReg, Mode: 0o755}, content: "vars"},
				entry{header: &tar.Header{Name: "./bbl-state.json", Typeflag: tar.TypeReg, Mode: 0o644}, content: "state"},
			)

			Expect(storage.ExtractTarGz(tarball, dest)).To(Succeed())

			Expect(os.ReadFile(filepath.Join(dest, "bbl-state.json"))).To(Equal([]byte("state")))
			Expect(os.ReadFile(filepath.Join(dest, "vars", "director-vars-file.yml"))).To(Equal([]byte("vars")))
			info, err := os.Stat(filepath.Join(dest, "vars", "director-vars-file.yml"))
			Expect(err).NotTo(HaveOccurred())
			Expect(info.Mode().Perm()).To(Equal(os.FileMode(0o755)))
		})

		It("extracts tarballs written by archiver v4, which include an entry for the root", func() {
			tarball := buildTarball(
				entry{header: &tar.Header{Name: "", Typeflag: tar.TypeDir, Mode: 0o755}},
				entry{header: &tar.Header{Name: "bbl-state.json", Typeflag: tar.TypeReg, Mode: 0o644}, content: "state"},
				entry{header: &tar.Header{Name: "vars", Typeflag: tar.TypeDir, Mode: 0o755}},
				entry{header: &tar.Header{Name: "vars/bbl-vars.yml", Typeflag: tar.TypeReg, Mode: 0o644}, content: "vars"},
			)

			Expect(storage.ExtractTarGz(tarball, dest)).To(Succeed())

			Expect(os.ReadFile(filepath.Join(dest, "bbl-state.json"))).To(Equal([]byte("state")))
			Expect(os.ReadFile(filepath.Join(dest, "vars", "bbl-vars.yml"))).To(Equal([]byte("vars")))
		})

		It("extracts hard links to files inside the destination", func() {
			tarball := buildTarball(
				entry{header: &tar.Header{Name: "bbl-state.json", Typeflag: tar.TypeReg, Mode: 0o644}, content: "state"},
				entry{header: &tar.Header{Name: "vars/hardlink", Typeflag: tar.TypeLink, Linkname: "bbl-state.json"}},
			)

			Expect(storage.ExtractTarGz(tarball, dest)).To(Succeed())

			Expect(os.ReadFile(filepath.Join(dest, "vars", "hardlink"))).To(Equal([]byte("state")))
		})

		It("returns an error if the input is not a gzipped tarball", func() {
			Expect(storage.ExtractTarGz(bytes.NewBufferString("not a tarball"), dest)).NotTo(Succeed())
		})

		It("creates the destination if it does not exist", func() {
			tarball := buildTarball(entry{header: &tar.Header{Name: "bbl-state.json", Typeflag: tar.TypeReg, Mode: 0o644}, content: "state"})
			missing := filepath.Join(tempDir, "missing", "state")

			Expect(storage.ExtractTarGz(tarball, missing)).To(Succeed())
			Expect(os.ReadFile(filepath.Join(missing, "bbl-state.json"))).To(Equal([]byte("state")))
		})

		Context("when the tarball tries to write outside of the destination", func() {
			It("rejects a file with a relative path", func() {
				tarball := buildTarball(entry{header: &tar.Header{Name: "../evil", Typeflag: tar.TypeReg, Mode: 0o644}, content: "evil"})

				Expect(storage.ExtractTarGz(tarball, dest)).NotTo(Succeed())
				Expect(filepath.Join(tempDir, "evil")).NotTo(BeAnExistingFile())
			})

			It("rejects a file with an absolute path", func() {
				target := filepath.Join(tempDir, "absolute-evil")
				tarball := buildTarball(entry{header: &tar.Header{Name: target, Typeflag: tar.TypeReg, Mode: 0o644}, content: "evil"})

				Expect(storage.ExtractTarGz(tarball, dest)).NotTo(Succeed())
				Expect(target).NotTo(BeAnExistingFile())
			})

			It("rejects a symbolic link that points outside", func() {
				tarball := buildTarball(entry{header: &tar.Header{Name: "link", Typeflag: tar.TypeSymlink, Linkname: "../outside"}})

				Expect(storage.ExtractTarGz(tarball, dest)).NotTo(Succeed())
				_, err := os.Lstat(filepath.Join(dest, "link"))
				Expect(err).To(HaveOccurred())
			})

			It("rejects a symbolic link that only points outside because a parent directory is a symbolic link", func() {
				tarball := buildTarball(
					entry{header: &tar.Header{Name: "x", Typeflag: tar.TypeSymlink, Linkname: "."}},
					entry{header: &tar.Header{Name: "x/z", Typeflag: tar.TypeSymlink, Linkname: "../outside"}},
				)

				Expect(storage.ExtractTarGz(tarball, dest)).NotTo(Succeed())
				_, err := os.Lstat(filepath.Join(dest, "z"))
				Expect(err).To(HaveOccurred())
			})

			It("rejects a symbolic link with an absolute target", func() {
				tarball := buildTarball(entry{header: &tar.Header{Name: "link", Typeflag: tar.TypeSymlink, Linkname: tempDir}})

				Expect(storage.ExtractTarGz(tarball, dest)).NotTo(Succeed())
			})

			It("rejects a hard link to a file outside", func() {
				Expect(os.WriteFile(filepath.Join(tempDir, "outside"), []byte("secret"), 0o600)).To(Succeed())
				tarball := buildTarball(entry{header: &tar.Header{Name: "hardlink", Typeflag: tar.TypeLink, Linkname: "../outside"}})

				Expect(storage.ExtractTarGz(tarball, dest)).NotTo(Succeed())
				_, err := os.Lstat(filepath.Join(dest, "hardlink"))
				Expect(err).To(HaveOccurred())
			})

			It("does not write through a symbolic link that already exists in the destination", func() {
				Expect(os.Mkdir(filepath.Join(tempDir, "outside-dir"), 0o755)).To(Succeed())
				Expect(os.Symlink(filepath.Join(tempDir, "outside-dir"), filepath.Join(dest, "escape"))).To(Succeed())
				tarball := buildTarball(entry{header: &tar.Header{Name: "escape/evil", Typeflag: tar.TypeReg, Mode: 0o644}, content: "evil"})

				Expect(storage.ExtractTarGz(tarball, dest)).NotTo(Succeed())
				Expect(filepath.Join(tempDir, "outside-dir", "evil")).NotTo(BeAnExistingFile())
			})
		})
	})
})
