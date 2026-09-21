// Package chunking splits Unicode text while retaining source page ranges.
package chunking

import (
	"fmt"
	"strings"
)

type Page struct {
	Text   string
	Number int
}
type Chunk struct {
	Index     int
	Text      string
	PageStart int
	PageEnd   int
}

func Split(pages []Page, size, overlap int) ([]Chunk, error) {
	if size < 1 || overlap < 0 || overlap >= size {
		return nil, fmt.Errorf("invalid chunk size/overlap")
	}
	var runes []rune
	var numbers []int
	for _, p := range pages {
		if len(runes) > 0 {
			runes = append(runes, '\n', '\n')
			numbers = append(numbers, p.Number, p.Number)
		}
		rs := []rune(p.Text)
		runes = append(runes, rs...)
		for range rs {
			numbers = append(numbers, p.Number)
		}
	}
	var out []Chunk
	for start := 0; start < len(runes); {
		end := start + size
		if end > len(runes) {
			end = len(runes)
		}
		if end < len(runes) {
			// Prefer paragraph/sentence boundaries in the last quarter of the window.
			for i := end - 1; i > start+size*3/4; i-- {
				if runes[i] == '\n' || runes[i] == '.' || runes[i] == '!' || runes[i] == '?' {
					end = i + 1
					break
				}
			}
		}
		lo, hi := start, end
		for lo < hi && strings.TrimSpace(string(runes[lo])) == "" {
			lo++
		}
		for hi > lo && strings.TrimSpace(string(runes[hi-1])) == "" {
			hi--
		}
		if lo < hi {
			out = append(out, Chunk{Index: len(out), Text: string(runes[lo:hi]), PageStart: numbers[lo], PageEnd: numbers[hi-1]})
		}
		if end == len(runes) {
			break
		}
		next := end - overlap
		if next <= start {
			next = start + 1
		}
		start = next
	}
	return out, nil
}
