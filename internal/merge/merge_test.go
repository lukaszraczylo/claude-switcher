package merge

import (
	"reflect"
	"testing"
)

func TestDeep(t *testing.T) {
	tests := []struct {
		dst, src, want map[string]any
		name           string
	}{
		{name: "nil dst", dst: nil, src: map[string]any{"a": 1}, want: map[string]any{"a": 1}},
		{name: "scalar replaces", dst: map[string]any{"a": 1}, src: map[string]any{"a": 2}, want: map[string]any{"a": 2}},
		{
			name: "nested maps merge",
			dst:  map[string]any{"p": map[string]any{"x": true, "y": true}},
			src:  map[string]any{"p": map[string]any{"x": false}},
			want: map[string]any{"p": map[string]any{"x": false, "y": true}},
		},
		{name: "list replaces", dst: map[string]any{"l": []any{1}}, src: map[string]any{"l": []any{2}}, want: map[string]any{"l": []any{2}}},
		{name: "map replaces scalar", dst: map[string]any{"a": 1}, src: map[string]any{"a": map[string]any{"b": 1}}, want: map[string]any{"a": map[string]any{"b": 1}}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := Deep(tc.dst, tc.src); !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("got %v, want %v", got, tc.want)
			}
		})
	}
}

func TestDeepDoesNotAliasSrc(t *testing.T) {
	src := map[string]any{"p": map[string]any{"x": 1}}
	got := Deep(nil, src)
	got["p"].(map[string]any)["x"] = 2
	if src["p"].(map[string]any)["x"] != 1 {
		t.Fatal("Deep aliased a nested src map")
	}
}

func TestCopyIsDeep(t *testing.T) {
	orig := map[string]any{"m": map[string]any{"k": 1}, "s": []any{map[string]any{"z": 1}}}
	c := Copy(orig)
	c["m"].(map[string]any)["k"] = 2
	c["s"].([]any)[0].(map[string]any)["z"] = 2
	if !reflect.DeepEqual(orig, map[string]any{"m": map[string]any{"k": 1}, "s": []any{map[string]any{"z": 1}}}) {
		t.Fatalf("Copy shared state: %v", orig)
	}
}
