package storage

import (
	"errors"
	"io"
	"time"
)

var ObjectNotFoundError = errors.New("Object not found")

type Version struct {
	Name    string    `json:"name"`
	Ref     string    `json:"ref"`
	Updated time.Time `json:"updated"`
}

// public only because []Object != []ObjectImpl :(
type Object interface {
	NewReader() (io.ReadCloser, error)
	NewWriter() io.WriteCloser
	Version() (Version, error)
}

type Bucket interface {
	GetAllObjects() ([]Object, error)
	Delete() error // test only
}

type Storage struct {
	Name   string
	Bucket Bucket
	Object Object
}

func (s Storage) GetAllNewerVersions(watermark Version) ([]Version, error) {
	objects, err := s.Bucket.GetAllObjects()
	if err != nil {
		return nil, err
	}
	versions := []Version{}
	for _, object := range objects {
		version, err := object.Version()
		if err != nil {
			return nil, err
		}
		if version.Updated.Before(watermark.Updated) {
			continue
		}
		versions = append(versions, version)
	}
	return versions, nil
}

func (s Storage) Version() (Version, error) {
	return s.Object.Version()
}

func (s Storage) Download(targetDir string) (Version, error) {
	reader, err := s.Object.NewReader()
	if err != nil {
		if err == ObjectNotFoundError {
			return s.Upload(targetDir)
		}
		return Version{}, err
	}
	defer reader.Close() // what happens if this errors?

	err = ExtractTarGz(reader, targetDir)
	if err != nil {
		return Version{}, err
	}

	return s.Version()
}

func (s Storage) Upload(filePath string) (Version, error) {
	writer := s.Object.NewWriter()

	err := WriteTarGz(filePath, writer)
	if err != nil {
		return Version{}, err
	}

	err = writer.Close()
	if err != nil {
		return Version{}, err
	}

	return s.Version()
}

// test cleanup only
func (s Storage) DeleteBucket() error {
	return s.Bucket.Delete()
}
