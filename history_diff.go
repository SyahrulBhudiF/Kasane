package main

import (
	"bytes"
	"strings"
	"unicode/utf8"
)

const (
	// A comparison is bounded so a large file cannot stall the UI or hold an
	// unbounded buffer. Restore does not depend on these limits.
	diffMaxBytes  = 256 << 10
	diffMaxLines  = 800
	diffMaxRender = 400
)

// diffLine is one rendered line. Kind is ' ', '-', or '+'.
type diffLine struct {
	kind byte
	text string
}

func isBinaryContent(data []byte) bool {
	return bytes.IndexByte(data, 0) >= 0 || !utf8.Valid(data)
}

// diffText compares two bounded texts. truncated reports that either input
// exceeded diffMaxLines or the rendered result hit diffMaxRender.
func diffText(before, after string) (lines []diffLine, truncated bool) {
	a, b := splitDiffLines(before), splitDiffLines(after)
	if len(a) > diffMaxLines || len(b) > diffMaxLines {
		return nil, true
	}
	width := len(b) + 1
	table := make([]uint16, (len(a)+1)*width)
	for i := len(a) - 1; i >= 0; i-- {
		for j := len(b) - 1; j >= 0; j-- {
			switch {
			case a[i] == b[j]:
				table[i*width+j] = table[(i+1)*width+j+1] + 1
			case table[(i+1)*width+j] >= table[i*width+j+1]:
				table[i*width+j] = table[(i+1)*width+j]
			default:
				table[i*width+j] = table[i*width+j+1]
			}
		}
	}
	i, j := 0, 0
	for i < len(a) && j < len(b) {
		switch {
		case a[i] == b[j]:
			lines = append(lines, diffLine{' ', a[i]})
			i++
			j++
		case table[(i+1)*width+j] >= table[i*width+j+1]:
			lines = append(lines, diffLine{'-', a[i]})
			i++
		default:
			lines = append(lines, diffLine{'+', b[j]})
			j++
		}
		if len(lines) >= diffMaxRender {
			return lines, true
		}
	}
	for ; i < len(a); i++ {
		lines = append(lines, diffLine{'-', a[i]})
	}
	for ; j < len(b); j++ {
		lines = append(lines, diffLine{'+', b[j]})
	}
	return lines, len(lines) > diffMaxRender
}

func splitDiffLines(s string) []string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	if s == "" {
		return nil
	}
	lines := strings.Split(s, "\n")
	if len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	return lines
}
