package chunking

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestUnicodeOverlapAndCoverage(t *testing.T) {
	text := strings.Repeat("абвгдежзий", 33)
	chunks, e := Split([]Page{{Text: text, Number: 2}}, 100, 20)
	if e != nil {
		t.Fatal(e)
	}
	restored := chunks[0].Text
	for i, c := range chunks {
		if !utf8.ValidString(c.Text) || len([]rune(c.Text)) > 100 || c.Index != i || c.PageStart != 2 {
			t.Fatalf("%+v", c)
		}
		if i > 0 {
			prev := []rune(chunks[i-1].Text)
			current := []rune(c.Text)
			if string(prev[len(prev)-20:]) != string(current[:20]) {
				t.Fatal("overlap lost")
			}
			restored += string(current[20:])
		}
	}
	if restored != text {
		t.Fatal("content lost")
	}
}
func TestBoundariesAndParameters(t *testing.T) {
	c, e := Split([]Page{{Text: "first page", Number: 1}, {Text: "second page", Number: 2}}, 100, 10)
	if e != nil || len(c) != 1 || c[0].PageStart != 1 || c[0].PageEnd != 2 {
		t.Fatalf("%+v %v", c, e)
	}
	for _, p := range [][2]int{{0, 0}, {10, 10}, {10, -1}} {
		if _, e = Split(nil, p[0], p[1]); e == nil {
			t.Fatal("invalid config accepted")
		}
	}
	c, e = Split([]Page{{Text: "   "}}, 10, 2)
	if e != nil || len(c) != 0 {
		t.Fatalf("%+v %v", c, e)
	}
}
