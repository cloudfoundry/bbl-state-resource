package fakes

import "io"

type ReadCloser struct {
	// Reader, if set, provides the data returned by Read.
	Reader io.Reader

	ReadCall struct {
		Receives struct {
			Buffer []byte
		}
		Returns struct {
			BytesRead int
			Error     error
		}
	}

	CloseCall struct {
		CallCount int
		Returns   struct {
			Error error
		}
	}
}

func (r *ReadCloser) Read(p []byte) (n int, err error) {
	r.ReadCall.Receives.Buffer = p
	if r.Reader != nil {
		return r.Reader.Read(p)
	}
	return r.ReadCall.Returns.BytesRead, r.ReadCall.Returns.Error
}

func (r *ReadCloser) Close() error {
	r.CloseCall.CallCount++
	return r.CloseCall.Returns.Error
}
