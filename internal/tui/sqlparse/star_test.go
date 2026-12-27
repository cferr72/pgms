package sqlparse

import (
	"reflect"
	"strings"
	"testing"
)

func TestStarAt(t *testing.T) {
	const none, item, other = "none", "item", "other" // an operator or no star; an item; a star of something else
	for _, c := range []struct{ text, want string }{
		{"SELECT *| FROM t", item},
		{"SELECT *|", item},
		{"SELECT ALL *| FROM t", item},
		{"SELECT DISTINCT *| FROM t", item},
		{"SELECT DISTINCT ON (a, f(b)) *| FROM t", item},
		{"SELECT a, f(b, c), d[1, 2], *| FROM t", item},
		{"SELECT a IS DISTINCT FROM b, *| FROM t", item},
		{"SELECT f(a) WITHIN GROUP (ORDER BY b), *| FROM t", item},
		{"SELECT a AS order, *| FROM t", item},
		{"SELECT *|, a FROM t", item},
		{"SELECT *| UNION SELECT 1", item},
		{"SELECT 1 FROM (SELECT *|) x", item},
		{"DELETE FROM t RETURNING *|", item},
		{"DELETE FROM t RETURNING a, o.*|", item},
		{"SELECT o.*| FROM t", item},
		{`SELECT s."T x".*| FROM t`, item},
		{"SELECT * | FROM t", none},
		{"SELECT a *| FROM t", none},
		{"SELECT a *| b FROM t", none},
		{"SELECT (a) *| FROM t", none},
		{"SELECT f(a) *| FROM t", none},
		{"SELECT 2 *| FROM t", none},
		{"SELECT a ~*| FROM t", none},
		{"SELECT '*|", none},
		{"SELECT * FROM t *|", none},
		{"SELECT count(*|) FROM t", other},
		{"SELECT count(o.*|) FROM t", other},
		{"SELECT f(a, *|) FROM t", other},
		{"SELECT f(DISTINCT o.*|) FROM t", other},
		{"SELECT (o).*| FROM t", other},
		{"SELECT o.*|::text FROM t", other},
		{"SELECT *| b FROM t", other},
		{"SELECT 1 FROM t, u.*|", other},
		{"SELECT a FROM t ORDER BY a, *|", other},
		{"UPDATE t SET a = 1, *|", other},
		{"INSERT INTO t SELECT 1 ON CONFLICT (a) DO UPDATE SET a = 1, *|", other},
	} {
		i := strings.IndexByte(c.text, '|')
		buf := []rune(c.text[:i] + c.text[i+1:])
		got := none
		s := StarAt(Tokenize(buf, 0, i).Tokens, Tokenize(buf, i, len(buf)).Tokens, i)
		if s != nil {
			got = other
			if s.Item {
				got = item
			}
			if s.Start != i-1 {
				t.Errorf("%s: starts at %d", c.text, s.Start)
			}
		}
		if got != c.want {
			t.Errorf("%s: %s, want %s", c.text, got, c.want)
		}
	}
}

// A guessed name is one the server may not give the column: checked on pg15 and
// pg18.
func TestSelectItemGuess(t *testing.T) {
	for text, want := range map[string]bool{
		"a": false, "t.a": false, "a b": false, "a AS b": false, "a + b c": false, "f(a, b)": false, "f(a) c": false,
		"a::text": false, "a::varchar(10)": false, "a::int[]": false, "a::double precision": false, "f(a)::int": false,
		"a::text b": false, "1 b": false, "CASE WHEN a THEN 1 END b": false, "sum(a) OVER w AS b": false,
		"sum(a) OVER w": true, "a AT LOCAL": true, "a AT TIME ZONE z": true, "a::timestamp with time zone": true,
		"interval '1' day": true, "a IS JSON OBJECT": true, "a ISNULL": true, "f(a) || f(b)": true, "a::int + b": true,
		"a::date AT TIME ZONE 'x'": true, "trim(a)": true, "CAST(a AS int)": true, "a + b": true, "s.f(a)": true,
	} {
		_, s := at(t, "SELECT "+text+", | FROM t")
		if got := s.Query.Select[0].Guess; got != want {
			t.Errorf("%s: guess %v (%q), want %v", text, got, s.Query.Select[0].OutputName(), want)
		}
	}
}

func TestMergedJoins(t *testing.T) {
	for _, c := range []struct {
		text   string
		want   []MergedJoin
		unread bool
	}{
		{"SELECT | FROM a JOIN b USING (k, id) JOIN c USING (x)", []MergedJoin{{[]string{"k", "id"}, 0, 1, 2}, {[]string{"x"}, 0, 2, 3}}, false},
		{"SELECT | FROM z, a JOIN (b JOIN c USING (y)) USING (x)", []MergedJoin{{[]string{"y"}, 2, 3, 4}, {[]string{"x"}, 1, 2, 4}}, false},
		{"SELECT | FROM a JOIN b ON true CROSS JOIN c", []MergedJoin{}, false},
		{"SELECT | FROM a NATURAL LEFT JOIN b", []MergedJoin{}, true},
		{"SELECT | FROM (a JOIN b ON true) j", []MergedJoin{}, true},
		{"SELECT | FROM a JOIN b USING (", []MergedJoin{{nil, 0, 1, 2}}, true},
	} {
		_, s := at(t, c.text)
		if got := s.Query.MergedJoins(); !reflect.DeepEqual(got, c.want) || s.Query.StarUnread != c.unread {
			t.Errorf("%s: %+v unread %v, want %+v %v", c.text, got, s.Query.StarUnread, c.want, c.unread)
		}
	}
}
