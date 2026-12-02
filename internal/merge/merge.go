// Package merge deep-merges JSON-style maps.
package merge

// Deep merges src into dst and returns dst. Nested maps merge key by key; any
// other src value replaces the dst value. A nil dst is allocated.
func Deep(dst, src map[string]any) map[string]any {
	if dst == nil {
		dst = make(map[string]any, len(src))
	}
	for k, sv := range src {
		sm, sok := sv.(map[string]any)
		dm, dok := dst[k].(map[string]any)
		if sok && dok {
			dst[k] = Deep(dm, sm)
			continue
		}
		if sok {
			dst[k] = Deep(nil, sm)
			continue
		}
		dst[k] = sv
	}
	return dst
}

// Copy returns a deep copy of m. Nested maps and slices are copied.
func Copy(m map[string]any) map[string]any {
	if m == nil {
		return nil
	}
	out := make(map[string]any, len(m))
	for k, v := range m {
		out[k] = copyValue(v)
	}
	return out
}

func copyValue(v any) any {
	switch t := v.(type) {
	case map[string]any:
		return Copy(t)
	case []any:
		s := make([]any, len(t))
		for i, e := range t {
			s[i] = copyValue(e)
		}
		return s
	default:
		return v
	}
}
