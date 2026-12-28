package fakes

import "bytes"

type WriteCloser struct {
	// Written collects everything written while WriteCall.Returns.Error is nil.
	Written bytes.Buffer

	WriteCall struct {
		Receives struct {
			Contents []byte
		}
		Returns struct {
			BytesWritten int
			Error        error
		}
	}

	CloseCall struct {
		CallCount int
		Returns   struct {
			Error error
		}
	}
}

func (r *WriteCloser) Write(p []byte) (n int, err error) {
	r.WriteCall.Receives.Contents = p
	if r.WriteCall.Returns.Error != nil {
		return r.WriteCall.Returns.BytesWritten, r.WriteCall.Returns.Error
	}
	return r.Written.Write(p)
}

func (r *WriteCloser) Close() error {
	r.CloseCall.CallCount++
	return r.CloseCall.Returns.Error
}
