// Download implements FR-B4-1: ranged file download over the dispatch
// bridge. Content travels base64-encoded in the result output; the
// caller pages through with offset/length (capped per request).
package files

import (
	"encoding/base64"
	"fmt"
	"io"
	"os"
)

// DownloadChunkCap limits how many bytes one download op returns.
const DownloadChunkCap int64 = 4 << 20

// Download returns up to length bytes of path starting at offset,
// plus the total file size so the client can page. length <= 0 means
// "up to the cap".
func Download(path string, offset, length int64) ([]byte, int64, error) {
	p, err := validateEditPath(path)
	if err != nil {
		return nil, 0, err
	}
	f, err := os.Open(p)
	if err != nil {
		return nil, 0, err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return nil, 0, err
	}
	total := fi.Size()
	if offset < 0 || offset > total {
		return nil, 0, fmt.Errorf("files: offset %d out of range (total %d)", offset, total)
	}
	if length <= 0 || length > DownloadChunkCap {
		length = DownloadChunkCap
	}
	if remain := total - offset; remain < length {
		length = remain
	}
	if _, err := f.Seek(offset, io.SeekStart); err != nil {
		return nil, 0, err
	}
	data := make([]byte, length)
	if _, err := io.ReadFull(f, data); err != nil {
		return nil, 0, err
	}
	return data, total, nil
}

// EncodeDownload wraps a downloaded page into the bridge output shape.
func EncodeDownload(data []byte, total int64) string {
	return fmt.Sprintf(`{"total":%d,"size":%d,"data_b64":"%s"}`, total, len(data), base64.StdEncoding.EncodeToString(data))
}
