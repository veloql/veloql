package composer

import (
	"fmt"
	"strings"
	"testing"
)

func TestCursorOffsetBoundsAndUTF8Columns(t *testing.T) {
	for _, test := range []struct {
		text               string
		line, column, want int
	}{
		{"", 1, 8, 0}, {"abc", 0, 2, 0}, {"abc", -2, 2, 0},
		{"abc\nxy", 1, -1, 0}, {"abc\nxy", 1, 99, 3},
		{"abc\nxy", 2, 1, 5}, {"abc\nxy", 9, 1, 6},
		{"abc\n", 2, 99, 4}, {"abc\n", 9, 1, 4},
		{"é🙂z\nxy", 1, 1, 0}, {"é🙂z\nxy", 1, 2, 1},
		{"é🙂z\nxy", 1, 3, 1}, {"é🙂z\nxy", 1, 6, 2},
		{"é🙂z\nxy", 1, 7, 3}, {"é🙂z\nxy", 1, 99, 3},
		{"é🙂z\nxy", 2, 1, 5}, {"é🙂z\nxy", 9, 1, 6},
	} {
		if got := CursorOffset(test.text, test.line, test.column); got != test.want {
			t.Errorf("%q at %d,%d: got %d, want %d", test.text, test.line, test.column, got, test.want)
		}
	}
}

func BenchmarkCursorOffsetSuffix(b *testing.B) {
	for _, size := range []int{0, 1024 * 1024} {
		b.Run(fmt.Sprint(size), func(b *testing.B) {
			text := "query Audit {\n" + strings.Repeat("x", size)
			b.ReportAllocs()
			for b.Loop() {
				if offset := CursorOffset(text, 1, 11); offset != 11 {
					b.Fatal(offset)
				}
			}
		})
	}
}
