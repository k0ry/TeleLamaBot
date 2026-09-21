// Package documents extracts text from user uploads. It never uses filenames as paths.
package documents

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"code.sajari.com/docconv/v2"
	"github.com/k0ry/TeleLamaBot/internal/chunking"
)

var (
	ErrFormat  = errors.New("unsupported format")
	ErrCorrupt = errors.New("corrupt document")
	ErrEmpty   = errors.New("empty document or PDF without text layer")
	ErrLarge   = errors.New("document exceeds limits")
)

type Parser struct {
	MaxBytes         int64
	MaxChars         int
	MaxExpandedBytes uint64
}

func FileType(name string) string { return strings.ToLower(filepath.Ext(name)) }
func Supported(name string) bool {
	switch FileType(name) {
	case ".txt", ".md", ".docx", ".pdf":
		return true
	}
	return false
}

func (p Parser) Parse(ctx context.Context, name string, data []byte) ([]chunking.Page, error) {
	if !Supported(name) {
		return nil, ErrFormat
	}
	if int64(len(data)) > p.MaxBytes {
		return nil, ErrLarge
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	var pages []chunking.Page
	switch FileType(name) {
	case ".txt", ".md":
		if !utf8.Valid(data) {
			return nil, fmt.Errorf("%w: expected UTF-8", ErrCorrupt)
		}
		pages = []chunking.Page{{Text: strings.TrimPrefix(string(data), "\ufeff")}}
	case ".docx":
		zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
		if err != nil {
			return nil, ErrCorrupt
		}
		limit := p.MaxExpandedBytes
		if limit == 0 {
			limit = 32 << 20
		}
		var total uint64
		found := false
		for _, f := range zr.File {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			if f.UncompressedSize64 > limit-total {
				return nil, ErrLarge
			}
			total += f.UncompressedSize64
			if f.Name == "word/document.xml" {
				found = true
			}
			// Read every member with an actual byte limit; ZIP metadata is untrusted.
			r, e := f.Open()
			if e != nil {
				return nil, ErrCorrupt
			}
			n, e := io.Copy(io.Discard, io.LimitReader(r, int64(f.UncompressedSize64)+1))
			r.Close()
			if e != nil || uint64(n) != f.UncompressedSize64 {
				return nil, ErrCorrupt
			}
		}
		if !found {
			return nil, ErrCorrupt
		}
		text, err := convertDocx(data)
		if err != nil {
			return nil, ErrCorrupt
		}
		pages = []chunking.Page{{Text: text}}
	case ".pdf":
		if !bytes.HasPrefix(data, []byte("%PDF-")) {
			return nil, ErrCorrupt
		}
		f, err := os.CreateTemp("", "telelama-*.pdf")
		if err != nil {
			return nil, err
		}
		defer os.Remove(f.Name())
		if _, err = f.Write(data); err != nil {
			f.Close()
			return nil, err
		}
		if err = f.Close(); err != nil {
			return nil, err
		}
		cmd := exec.CommandContext(ctx, "pdftotext", "-layout", "-enc", "UTF-8", f.Name(), "-")
		output := &boundedBuffer{max: p.MaxChars*4 + 4096}
		cmd.Stdout = output
		if err = cmd.Run(); err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			if output.exceeded {
				return nil, ErrLarge
			}
			if errors.Is(err, exec.ErrNotFound) {
				return nil, fmt.Errorf("pdftotext unavailable: %w", err)
			}
			return nil, ErrCorrupt
		}
		for i, text := range strings.Split(output.String(), "\f") {
			pages = append(pages, chunking.Page{Text: text, Number: i + 1})
		}
	}
	count := 0
	nonempty := false
	for i := range pages {
		pages[i].Text = strings.ReplaceAll(strings.ReplaceAll(pages[i].Text, "\r\n", "\n"), "\r", "\n")
		pages[i].Text = strings.ReplaceAll(pages[i].Text, "\x00", "")
		count += utf8.RuneCountInString(pages[i].Text)
		nonempty = nonempty || strings.TrimSpace(pages[i].Text) != ""
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if count > p.MaxChars {
		return nil, ErrLarge
	}
	if !nonempty {
		return nil, ErrEmpty
	}
	return pages, nil
}

type boundedBuffer struct {
	bytes.Buffer
	max      int
	exceeded bool
}

func (b *boundedBuffer) Write(p []byte) (int, error) {
	if len(p) > b.max-b.Len() {
		b.exceeded = true
		return 0, ErrLarge
	}
	return b.Buffer.Write(p)
}

// Some malformed ZIP relationships can panic in the upstream parser. Keep this
// recovery at the untrusted parser boundary, not around the entire application.
func convertDocx(data []byte) (text string, err error) {
	defer func() {
		if recover() != nil {
			text = ""
			err = ErrCorrupt
		}
	}()
	text, _, err = docconv.ConvertDocx(bytes.NewReader(data))
	return
}
