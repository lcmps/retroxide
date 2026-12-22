package utf8cut

import "testing"

func TestBytesEndsOnAWholeCharacter(t *testing.T) {
	for _, test := range []struct {
		text  string
		limit int
		want  string
	}{
		{"short", 10, "short"},
		{"exactly", 7, "exactly"},
		{"cut here", 3, "cut"},
		{"ação", 2, "a"},
		{"ação", 3, "aç"},
		{"日本", 4, "日"},
		{"x", 0, ""},
		{"x", -1, ""},
	} {
		if got := Bytes(test.text, test.limit); got != test.want {
			t.Errorf("Bytes(%q, %d) = %q, want %q", test.text, test.limit, got, test.want)
		}
	}
}
