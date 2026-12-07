package main

import (
	"strings"
	"testing"
)

func TestDiffText(t *testing.T) {
	lines, truncated := diffText("a\nb\nc\n", "a\nc\nd\n")
	if truncated {
		t.Fatal("small diff was truncated")
	}
	var got []string
	for _, line := range lines {
		got = append(got, string(line.kind)+line.text)
	}
	want := []string{" a", "-b", " c", "+d"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("diff = %q, want %q", got, want)
	}
}

func TestDiffTextBoundsAndBinary(t *testing.T) {
	large := strings.Repeat("line\n", diffMaxLines+1)
	if _, truncated := diffText(large, "small"); !truncated {
		t.Fatal("oversized input was not truncated")
	}
	if !isBinaryContent([]byte{0, 1, 2}) || !isBinaryContent([]byte{0xff, 0xfe}) {
		t.Fatal("binary content was treated as text")
	}
	if isBinaryContent([]byte("plain text\n")) {
		t.Fatal("text was treated as binary")
	}
}
