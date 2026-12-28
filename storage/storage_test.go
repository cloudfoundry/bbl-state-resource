package storage_test

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"io/ioutil"
	"os"
	"path/filepath"
	"time"

	"github.com/cloudfoundry/bbl-state-resource/fakes"
	"github.com/cloudfoundry/bbl-state-resource/storage"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("Storage", func() {
	var (
		storageDir      string
		filename        string
		nestedDirectory string
		store           storage.Storage
		fakeObject      *fakes.Object
		fakeBucket      *fakes.Bucket
		fakeReadCloser  *fakes.ReadCloser
		fakeWriteCloser *fakes.WriteCloser
	)

	BeforeEach(func() {
		fakeReadCloser = &fakes.ReadCloser{}
		fakeWriteCloser = &fakes.WriteCloser{}

		fakeObject = &fakes.Object{}
		fakeObject.NewReaderCall.Returns.ReadCloser = fakeReadCloser
		fakeObject.NewWriterCall.Returns.WriteCloser = fakeWriteCloser
		fakeObject.VersionCall.Returns.Version = storage.Version{Name: "passionfruit", Ref: "fresh-version", Updated: time.Unix(1, 0)}

		fakeObject2 := &fakes.Object{}
		fakeObject2.VersionCall.Returns.Version = storage.Version{Name: "kiwi", Ref: "rotten-version", Updated: time.Unix(-1, 0)}

		fakeObject3 := &fakes.Object{}
		fakeObject3.VersionCall.Returns.Version = storage.Version{Name: "breadfruit", Ref: "fresh-version", Updated: time.Unix(1, 0)}

		fakeObject4 := &fakes.Object{}
		fakeObject4.VersionCall.Returns.Version = storage.Version{Name: "noni", Ref: "rotten-version", Updated: time.Unix(-1, 0)}

		fakeObject5 := &fakes.Object{}
		fakeObject5.VersionCall.Returns.Version = storage.Version{Name: "passionfruit", Ref: "ripe-version", Updated: time.Unix(0, 0)}

		fakeBucket = &fakes.Bucket{}
		fakeBucket.ObjectsCall.Returns.Objects = []storage.Object{fakeObject, fakeObject2, fakeObject3, fakeObject4, fakeObject5}

		By("creating a temporary directory to walk", func() {
			var err error
			storageDir, err = ioutil.TempDir("", "storage_dir")
			Expect(err).NotTo(HaveOccurred())
			filename = filepath.Join(storageDir, "bbl-state.json")
			bblStateFile, err := os.Create(filename)
			Expect(err).NotTo(HaveOccurred())
			defer bblStateFile.Close()

			bblStateContents := fmt.Sprintf(`{"version": 14, "randomDir": "%s"}`, storageDir)
			_, err = bblStateFile.Write([]byte(bblStateContents))
			Expect(err).NotTo(HaveOccurred())

			nestedDirectory = filepath.Join(storageDir, "nested-dir")
			err = os.MkdirAll(nestedDirectory, os.ModePerm)
			Expect(err).NotTo(HaveOccurred())

			nestedFilename := filepath.Join(nestedDirectory, "nested-data.json")
			nestedDataFile, err := os.Create(nestedFilename)
			Expect(err).NotTo(HaveOccurred())
			defer nestedDataFile.Close()

			nestedDataContents := fmt.Sprintf(`{"version": 999, "randomDir": "%s"}`, nestedDirectory)
			_, err = nestedDataFile.Write([]byte(nestedDataContents))
			Expect(err).NotTo(HaveOccurred())
		})

		store = storage.Storage{
			Name:   "passionfruit",
			Bucket: fakeBucket,
			Object: fakeObject,
		}
	})

	AfterEach(func() {
		_ = os.RemoveAll(storageDir) // ignore the error
	})

	Describe("Upload", func() {
		It("tars the contents of filepath and uploads them", func() {
			version, err := store.Upload(storageDir)
			Expect(err).NotTo(HaveOccurred())
			Expect(version.Ref).To(Equal("fresh-version"))

			Expect(tarballContents(fakeWriteCloser.Written.Bytes())).To(Equal(map[string]string{
				"bbl-state.json":              fmt.Sprintf(`{"version": 14, "randomDir": "%s"}`, storageDir),
				"nested-dir/":                 "",
				"nested-dir/nested-data.json": fmt.Sprintf(`{"version": 999, "randomDir": "%s"}`, nestedDirectory),
			}))

			Expect(fakeWriteCloser.CloseCall.CallCount).To(Equal(1))
		})

		Context("when writing the tarball returns an error", func() {
			BeforeEach(func() {
				fakeWriteCloser.WriteCall.Returns.Error = errors.New("coconut")
			})

			It("returns an error and does not finish the upload", func() {
				_, err := store.Upload(storageDir)
				Expect(err).To(MatchError(ContainSubstring("coconut")))

				Expect(fakeWriteCloser.CloseCall.CallCount).To(Equal(0))
			})
		})

		Context("when the directory can not be read", func() {
			It("returns an error and does not finish the upload", func() {
				_, err := store.Upload(filepath.Join(storageDir, "does-not-exist"))
				Expect(err).To(HaveOccurred())

				Expect(fakeWriteCloser.CloseCall.CallCount).To(Equal(0))
			})
		})

		Context("when closing the writer returns an error", func() {
			BeforeEach(func() {
				fakeWriteCloser.CloseCall.Returns.Error = errors.New("mango")
			})

			It("returns an error", func() {
				_, err := store.Upload(storageDir)
				Expect(err).To(MatchError("mango"))
			})
		})
	})

	Describe("Download", func() {
		var targetDir string

		BeforeEach(func() {
			targetDir = filepath.Join(storageDir, "target")
			fakeReadCloser.Reader = bytes.NewReader(tarball(map[string]string{
				"bbl-state.json":    `{"version": 14}`,
				"vars/":             "",
				"vars/bbl-vars.yml": "some: vars",
				"terraform/main.tf": "resource {}",
			}))
		})

		Context("when the object already exists", func() {
			It("downloads the object and untars it", func() {
				version, err := store.Download(targetDir)
				Expect(err).NotTo(HaveOccurred())
				Expect(version.Ref).To(Equal("fresh-version"))

				Expect(os.ReadFile(filepath.Join(targetDir, "bbl-state.json"))).To(Equal([]byte(`{"version": 14}`)))
				Expect(os.ReadFile(filepath.Join(targetDir, "vars", "bbl-vars.yml"))).To(Equal([]byte("some: vars")))
				Expect(os.ReadFile(filepath.Join(targetDir, "terraform", "main.tf"))).To(Equal([]byte("resource {}")))

				Expect(fakeReadCloser.CloseCall.CallCount).To(Equal(1))
				Expect(fakeWriteCloser.CloseCall.CallCount).To(Equal(0))
			})
		})

		Context("when the object does not exist", func() {
			BeforeEach(func() {
				fakeObject.NewReaderCall.Returns.Error = storage.ObjectNotFoundError
			})

			It("uploads an the appropriate object", func() {
				version, err := store.Download(storageDir)
				Expect(err).NotTo(HaveOccurred())
				Expect(version.Ref).To(Equal("fresh-version"))

				Expect(tarballContents(fakeWriteCloser.Written.Bytes())).To(HaveKey("bbl-state.json"))
				Expect(tarballContents(fakeWriteCloser.Written.Bytes())).To(HaveKey("nested-dir/nested-data.json"))

				Expect(fakeReadCloser.CloseCall.CallCount).To(Equal(0))
				Expect(fakeWriteCloser.CloseCall.CallCount).To(Equal(1))
			})
		})

		Context("when reading the object returns an error", func() {
			BeforeEach(func() {
				fakeObject.NewReaderCall.Returns.Error = errors.New("papaya")
			})

			It("returns the error", func() {
				_, err := store.Download(targetDir)
				Expect(err).To(MatchError("papaya"))

				Expect(fakeReadCloser.CloseCall.CallCount).To(Equal(0))
				Expect(fakeWriteCloser.CloseCall.CallCount).To(Equal(0))
			})
		})

		Context("when the object is not a gzipped tarball", func() {
			BeforeEach(func() {
				fakeReadCloser.Reader = bytes.NewBufferString("not a tarball")
			})

			It("returns the error", func() {
				_, err := store.Download(targetDir)
				Expect(err).To(HaveOccurred())

				Expect(fakeReadCloser.CloseCall.CallCount).To(Equal(1))
				Expect(fakeWriteCloser.CloseCall.CallCount).To(Equal(0))
			})
		})

		Context("when the tarball tries to write outside of the target directory", func() {
			BeforeEach(func() {
				fakeReadCloser.Reader = bytes.NewReader(tarball(map[string]string{"../escaped": "evil"}))
			})

			It("returns an error and does not write the file", func() {
				_, err := store.Download(targetDir)
				Expect(err).To(HaveOccurred())

				Expect(filepath.Join(storageDir, "escaped")).NotTo(BeAnExistingFile())
			})
		})

		Context("when the fetching the version of the object errors", func() {
			BeforeEach(func() {
				fakeObject.VersionCall.Returns.Error = errors.New("mango")
			})

			It("returns the error", func() {
				_, err := store.Download(targetDir)
				Expect(err).To(MatchError("mango"))
			})
		})
	})

	Describe("Version", func() {
		It("returns the objects version", func() {
			version, err := store.Version()
			Expect(err).NotTo(HaveOccurred())
			Expect(version.Ref).To(Equal("fresh-version"))
			Expect(version.Name).To(Equal("passionfruit"))
		})

		Context("when the underlying object errors", func() {
			BeforeEach(func() {
				fakeObject.VersionCall.Returns.Error = errors.New("mango")
			})

			It("returns the error", func() {
				_, err := store.Version()
				Expect(err).To(MatchError("mango"))
			})
		})
	})

	Describe("GetAllNewerVersions", func() {
		var version storage.Version
		BeforeEach(func() {
			version = storage.Version{Name: "passionfruit", Ref: "old-version", Updated: time.Unix(0, 0)}
		})

		It("returns the versions for each newer object in the bucket", func() {
			versions, err := store.GetAllNewerVersions(version)
			Expect(err).NotTo(HaveOccurred())
			Expect(versions).To(ConsistOf([]storage.Version{
				{Name: "passionfruit", Ref: "fresh-version", Updated: time.Unix(1, 0)},
				{Name: "breadfruit", Ref: "fresh-version", Updated: time.Unix(1, 0)},
				{Name: "passionfruit", Ref: "ripe-version", Updated: time.Unix(0, 0)},
			}))
		})

		Context("when we fail to list buckets", func() {
			BeforeEach(func() {
				fakeBucket.ObjectsCall.Returns.Error = errors.New("durian")
			})

			It("returns the error", func() {
				_, err := store.GetAllNewerVersions(version)
				Expect(err).To(MatchError("durian"))
			})
		})

		Context("when we fail to query an object's version", func() {
			BeforeEach(func() {
				fakeBucket.ObjectsCall.Returns.Error = errors.New("durian")
			})

			It("returns the error", func() {
				_, err := store.GetAllNewerVersions(version)
				Expect(err).To(MatchError("durian"))
			})
		})
	})
})

// tarball builds a gzipped tarball. Names that end with a slash become directories.
func tarball(entries map[string]string) []byte {
	buffer := &bytes.Buffer{}
	gzipWriter := gzip.NewWriter(buffer)
	tarWriter := tar.NewWriter(gzipWriter)
	for name, content := range entries {
		header := &tar.Header{Name: name, Typeflag: tar.TypeReg, Mode: 0o644, Size: int64(len(content))}
		if name[len(name)-1] == '/' {
			header = &tar.Header{Name: name, Typeflag: tar.TypeDir, Mode: 0o755}
		}
		Expect(tarWriter.WriteHeader(header)).To(Succeed())
		_, err := tarWriter.Write([]byte(content))
		Expect(err).NotTo(HaveOccurred())
	}
	Expect(tarWriter.Close()).To(Succeed())
	Expect(gzipWriter.Close()).To(Succeed())
	return buffer.Bytes()
}

// tarballContents maps the names of the entries of a gzipped tarball to their content.
func tarballContents(data []byte) map[string]string {
	gzipReader, err := gzip.NewReader(bytes.NewReader(data))
	Expect(err).NotTo(HaveOccurred())
	tarReader := tar.NewReader(gzipReader)

	contents := map[string]string{}
	for {
		header, err := tarReader.Next()
		if err == io.EOF {
			return contents
		}
		Expect(err).NotTo(HaveOccurred())
		content, err := io.ReadAll(tarReader)
		Expect(err).NotTo(HaveOccurred())
		contents[header.Name] = string(content)
	}
}
