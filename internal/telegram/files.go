package telegram

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"strings"
)

var ErrFileTooLarge = errors.New("file exceeds download limit")

type Document struct {
	FileID   string `json:"file_id"`
	FileName string `json:"file_name"`
	MimeType string `json:"mime_type"`
	FileSize int64  `json:"file_size"`
}
type File struct {
	FilePath string `json:"file_path"`
	FileSize int64  `json:"file_size"`
}

func (c *Client) Download(ctx context.Context, fileID string, limit int64) ([]byte, error) {
	f, err := doJSON[File](ctx, c, "/getFile", map[string]string{"file_id": fileID})
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, fmt.Errorf("getFile failed")
	}
	if f.FileSize > limit {
		return nil, ErrFileTooLarge
	}
	if f.FilePath == "" || path.Clean(f.FilePath) != f.FilePath || strings.HasPrefix(f.FilePath, "/") || strings.Contains(f.FilePath, "\\") || strings.HasPrefix(f.FilePath, "../") {
		return nil, fmt.Errorf("invalid Telegram file path")
	}
	segments := strings.Split(f.FilePath, "/")
	for i := range segments {
		segments[i] = url.PathEscape(segments[i])
	}
	req, err := http.NewRequestWithContext(ctx, "GET", c.fileBaseURL+"/"+strings.Join(segments, "/"), nil)
	if err != nil {
		return nil, fmt.Errorf("invalid download request")
	}
	client := *c.httpClient
	client.CheckRedirect = func(_ *http.Request, _ []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, fmt.Errorf("Telegram download failed")
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("Telegram download HTTP %d", resp.StatusCode)
	}
	if resp.ContentLength > limit {
		return nil, ErrFileTooLarge
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, fmt.Errorf("Telegram download interrupted")
	}
	if int64(len(data)) > limit {
		return nil, ErrFileTooLarge
	}
	return data, nil
}
