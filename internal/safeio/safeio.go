package safeio

import "io"

// Close closes a resource while explicitly consuming any close error.
func Close(closer io.Closer) {
	if closer == nil {
		return
	}
	if err := closer.Close(); err != nil {
		return
	}
}

// ReadAllLimitBestEffort reads up to limit bytes and returns any bytes that were
// read even if the underlying reader also returned an error.
func ReadAllLimitBestEffort(r io.Reader, limit int64) []byte {
	if r == nil {
		return nil
	}
	reader := r
	if limit > 0 {
		reader = io.LimitReader(r, limit)
	}
	data, err := io.ReadAll(reader)
	if err != nil && len(data) == 0 {
		return nil
	}
	return data
}
