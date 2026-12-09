package desktop

import (
	"reflect"
	"testing"
)

func TestExpand(t *testing.T) {
	cases := []struct {
		cmd, path string
		name      string
		args      []string
	}{
		{"code", "/r", "code", []string{"/r"}},
		{"zed --new", "/r", "zed", []string{"--new", "/r"}},
		{"kitty --directory={path}", "/my repo", "kitty", []string{"--directory=/my repo"}},
		{"nvim-qt", "", "nvim-qt", []string{}},
	}
	for _, c := range cases {
		name, args := expand(c.cmd, c.path)
		if name != c.name || !reflect.DeepEqual(args, c.args) {
			t.Errorf("expand(%q, %q) = %q %q, want %q %q", c.cmd, c.path, name, args, c.name, c.args)
		}
	}
}
