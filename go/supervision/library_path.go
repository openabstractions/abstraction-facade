package supervision

import "unicode/utf16"

// MaxLibraryPath is MAX_PATH without its terminating UTF-16 code unit.
const MaxLibraryPath = 259

// UTF16Len counts the code units used by Windows library paths.
func UTF16Len(s string) int { return len(utf16.Encode([]rune(s))) }

// LongestOpen counts a library's longest path, including its extra separators.
func LongestOpen(base string, extra int, files []string) int {
	longest := 0
	for _, rel := range files {
		if n := UTF16Len(base) + 1 + UTF16Len(rel) + extra; n > longest {
			longest = n
		}
	}
	return longest
}
