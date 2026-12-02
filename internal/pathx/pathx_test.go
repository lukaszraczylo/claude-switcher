package pathx

import (
	"os"
	"path/filepath"
	"testing"
)

func TestWithin(t *testing.T) {
	tests := []struct {
		parent, child string
		want, atOr    bool
	}{
		{"/a/b", "/a/b/c", true, true},
		{"/a/b", "/a/b/c/d", true, true},
		{"/a/b", "/a/b", false, true},
		{"/a/b", "/a/bc", false, false},
		{"/a/b", "/a", false, false},
		{"/a/b", "/x/y", false, false},
		{"/", "/a", true, true},
	}
	for _, tc := range tests {
		t.Run(tc.parent+"|"+tc.child, func(t *testing.T) {
			if got := Within(tc.parent, tc.child); got != tc.want {
				t.Errorf("Within = %v, want %v", got, tc.want)
			}
			if got := AtOrWithin(tc.parent, tc.child); got != tc.atOr {
				t.Errorf("AtOrWithin = %v, want %v", got, tc.atOr)
			}
		})
	}
}

func TestReal(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(root, "target")
	if err := os.Mkdir(target, 0o750); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "link")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	tests := []struct{ name, in, want string }{
		{"existing", target, target},
		{"symlink", link, target},
		{"missing under symlink", filepath.Join(link, "a", "b"), filepath.Join(target, "a", "b")},
		{"missing", filepath.Join(root, "nope"), filepath.Join(root, "nope")},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := Real(tc.in)
			if err != nil {
				t.Fatal(err)
			}
			if got != tc.want {
				t.Errorf("Real(%s) = %s, want %s", tc.in, got, tc.want)
			}
		})
	}
}
