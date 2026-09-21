package documents

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"github.com/k0ry/TeleLamaBot/internal/testfixture"
	"os/exec"
	"strings"
	"testing"
)

func parser() Parser { return Parser{MaxBytes: 1 << 20, MaxChars: 10000} }
func TestParseFormats(t *testing.T) {
	for _, name := range []string{"note.txt", "note.md", "UPPER.TXT"} {
		t.Run(name, func(t *testing.T) {
			p, e := parser().Parse(context.Background(), name, []byte("Отпуск\r\n25 дней"))
			if e != nil || p[0].Text != "Отпуск\n25 дней" {
				t.Fatalf("%+v %v", p, e)
			}
		})
	}
	p, e := parser().Parse(context.Background(), "policy.docx", testfixture.DOCX("25 vacation days"))
	if e != nil || !strings.Contains(p[0].Text, "25 vacation days") || !strings.Contains(p[0].Text, "Table cell") {
		t.Fatalf("%+v %v", p, e)
	}
}
func TestPDFPages(t *testing.T) {
	if _, e := exec.LookPath("pdftotext"); e != nil {
		t.Fatal("install Poppler to run required PDF tests")
	}
	p, e := parser().Parse(context.Background(), "policy.pdf", testfixture.PDF("First page", "Vacation: 25 days"))
	if e != nil || len(p) < 2 || p[1].Number != 2 || !strings.Contains(p[1].Text, "25 days") {
		t.Fatalf("%+v %v", p, e)
	}
}
func TestInvalidDocuments(t *testing.T) {
	for _, tc := range []struct {
		name string
		data []byte
		want error
	}{{"a.exe", nil, ErrFormat}, {"a.txt", []byte(" \n"), ErrEmpty}, {"a.pdf", []byte("%PDF-1.4 broken"), ErrCorrupt}, {"a.docx", []byte("broken"), ErrCorrupt}, {"a.txt", []byte{0xff}, ErrCorrupt}, {"a.txt", []byte(strings.Repeat("x", 10001)), ErrLarge}} {
		t.Run(tc.name+tc.want.Error(), func(t *testing.T) {
			_, e := parser().Parse(context.Background(), tc.name, tc.data)
			if !errors.Is(e, tc.want) {
				t.Fatalf("got %v want %v", e, tc.want)
			}
		})
	}
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	f, _ := z.Create("word/document.xml")
	f.Write([]byte("<broken>"))
	z.Close()
	if _, e := parser().Parse(context.Background(), "missing-types.docx", b.Bytes()); !errors.Is(e, ErrCorrupt) {
		t.Fatal(e)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, e := parser().Parse(ctx, "a.txt", []byte("x")); !errors.Is(e, context.Canceled) {
		t.Fatal(e)
	}
	p := parser()
	p.MaxExpandedBytes = 20
	if _, e := p.Parse(context.Background(), "a.docx", testfixture.DOCX("long enough")); !errors.Is(e, ErrLarge) {
		t.Fatal(e)
	}
}
