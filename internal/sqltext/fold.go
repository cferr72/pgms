package sqltext

// fold.go is the one ASCII case folding: PostgreSQL's lexer folds keywords in
// ASCII only, and pg_strcasecmp and guc_name_compare compare that way, so the
// dotless ı is no I and the long ſ no S, which strings.ToUpper and
// strings.EqualFold make them.

// UpperASCII raises a–z and keeps every other byte.
func UpperASCII(s string) string {
	b := []byte(s)
	for i, c := range b {
		if 'a' <= c && c <= 'z' {
			b[i] = c - ('a' - 'A')
		}
	}
	return string(b)
}

// LowerASCII lowers A–Z and keeps every other byte.
func LowerASCII(s string) string {
	b := []byte(s)
	for i, c := range b {
		b[i] = lowerByte(c)
	}
	return string(b)
}

// EqualFoldASCII reports whether a and b are equal but for the case of their
// ASCII letters.
func EqualFoldASCII(a, b string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range len(a) {
		if lowerByte(a[i]) != lowerByte(b[i]) {
			return false
		}
	}
	return true
}

func lowerByte(c byte) byte {
	if 'A' <= c && c <= 'Z' {
		return c + ('a' - 'A')
	}
	return c
}
