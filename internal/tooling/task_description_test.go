package tooling

import "testing"

func TestTaskDescription(t *testing.T) {
	for _, tc := range []struct{ input, want string }{
		{"  Проверить\r\n\tвывод\u202e\x00 сборки  ", "Проверить вывод сборки"},
		{"\t\u200f\x1b\u00a0", ""},
		{"Build", "Build"},
	} {
		if got := TaskDescription(tc.input); got != tc.want {
			t.Errorf("TaskDescription(%q) = %q; want %q", tc.input, got, tc.want)
		}
	}
}
