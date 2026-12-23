package sqledit

import (
	"strings"
	"testing"

	"github.com/radix29/pgms/internal/sqltext"
	"github.com/radix29/tuikit/controls/editor"
)

// markPairs returns text with the caret '|' removed and what find marks there
// wrapped in «».
func markPairs(t *testing.T, find editor.PairFinder, text string) string {
	t.Helper()
	before, after, ok := strings.Cut(text, "|")
	if !ok {
		t.Fatalf("no caret in %q", text)
	}
	doc := docOf(runesOf(strings.Split(before+after, "\n")...))
	row := strings.Count(before, "\n")
	col := len([]rune(before[strings.LastIndex(before, "\n")+1:]))
	lines := make([]string, doc.Len())
	spans := find(doc, row, col)
	for i := range lines {
		var sb strings.Builder
		for j, r := range doc.Line(i) {
			for _, s := range spans {
				if s.Row == i && s.Start == j {
					sb.WriteString("«")
				}
			}
			sb.WriteRune(r)
			for _, s := range spans {
				if s.Row == i && s.Start+s.Len-1 == j {
					sb.WriteString("»")
				}
			}
		}
		lines[i] = sb.String()
	}
	return strings.Join(lines, "\n")
}

type pairExample struct{ name, in, want string }

func TestPairAt(t *testing.T) {
	for _, c := range []pairExample{
		{"before opener", "SELECT |(1)", "SELECT «(»1«)»"},
		{"after opener", "SELECT (|1)", "SELECT «(»1«)»"},
		{"after closer", "SELECT (1)|", "SELECT «(»1«)»"},
		{"before closer", "SELECT (1|)", "SELECT «(»1«)»"},
		{"nested, closer just typed", "f(g(1)|)", "f(g«(»1«)»)"},
		{"nested, opener right", "(|(1))", "(«(»1«)»)"},
		{"across lines", "IN (\n1\n|)", "IN «(»\n1\n«)»"},
		{"not at a token", "SELECT (1|1)", "SELECT (11)"},
		{"unclosed", "SELECT (|1", "SELECT (1"},
		{"stray closer", "SELECT 1)|", "SELECT 1)"},
		{"brackets", "SELECT a[b[1]]|", "SELECT a«[»b[1]«]»"},
		{"bracket and paren", "SELECT ARRAY[|(1)]", "SELECT ARRAY[«(»1«)»]"},
		{"bracket left open in parens", "SELECT (a[1)|", "SELECT «(»a[1«)»"},
		{"strings, comments and names", "(|')' E'\\')' /* ) /* ) */ ) */ \")\" -- )\n)", "«(»')' E'\\')' /* ) /* ) */ ) */ \")\" -- )\n«)»"},
		{"caret in a string", "SELECT '(|)'", "SELECT '()'"},
		{"caret in a comment", "/*\n(|)\n*/", "/*\n()\n*/"},
		{"caret in a name", "SELECT \"a(|b)\"", "SELECT \"a(b)\""},
		{"literal over lines", "(|'\n)\n')", "«(»'\n)\n'«)»"},
		{"not across a statement", "SELECT (|1; SELECT 2)", "SELECT (1; SELECT 2)"},
		{"statement on a later line", "SELECT (;\n\nSELECT (1)|", "SELECT (;\n\nSELECT «(»1«)»"},
		{"wide runes", "SELECT '日本' + (1)|", "SELECT '日本' + «(»1«)»"},

		{"case", "SELECT CA|SE WHEN a THEN 2 END", "SELECT «CASE» WHEN a THEN 2 «END»"},
		{"lower case", "select case when a then 2 end|", "select «case» when a then 2 «end»"},
		{"nested case", "CASE WHEN CASE WHEN a THEN b END| THEN 1 END", "CASE WHEN «CASE» WHEN a THEN b «END» THEN 1 END"},
		{"paren next to a keyword", "(|CASE WHEN a THEN 2 END)", "(«CASE» WHEN a THEN 2 «END»)"},
		{"unclosed case", "SELECT CASE|; END", "SELECT CASE; END"},
		{"case left open in parens", "CASE WHEN (CASE WHEN a) THEN 1 END|", "«CASE» WHEN (CASE WHEN a) THEN 1 «END»"},
		{"part of a word", "SELECT end|_date", "SELECT end_date"},
		{"dotted name", "SELECT CASE WHEN t.end THEN 1 END|", "SELECT «CASE» WHEN t.end THEN 1 «END»"},
		{"dotted name beside a paren", "SELECT (t.end|)", "SELECT «(»t.end«)»"},
		{"label", "SELECT CASE WHEN a THEN 1 END AS end|", "SELECT CASE WHEN a THEN 1 END AS end"},
		{"IF and LOOP are SQL's words", "DROP TABLE IF| EXISTS loop", "DROP TABLE IF EXISTS loop"},

		{"transaction", "BEGIN|; SELECT 1; END;", "BEGIN; SELECT 1; END;"},
		{"transaction's end", "BEGIN;\nSELECT 1;\nEND|;", "BEGIN;\nSELECT 1;\nEND;"},
		{"transaction, last token", "BEGIN|", "BEGIN"},
		{"atomic", "CREATE FUNCTION f() RETURNS int\nBEGIN| ATOMIC\nSELECT CASE WHEN a THEN 1 END;\nSELECT 2;\nEND;",
			"CREATE FUNCTION f() RETURNS int\n«BEGIN» ATOMIC\nSELECT CASE WHEN a THEN 1 END;\nSELECT 2;\n«END»;"},
		{"atomic's end", "BEGIN;\nCREATE FUNCTION f() RETURNS int BEGIN ATOMIC SELECT 1;\nSELECT 2;\nE|ND;",
			"BEGIN;\nCREATE FUNCTION f() RETURNS int «BEGIN» ATOMIC SELECT 1;\nSELECT 2;\n«END»;"},
		{"after atomic", "CREATE FUNCTION f() RETURNS int BEGIN ATOMIC SELECT 1;\nEND;\nEND|;",
			"CREATE FUNCTION f() RETURNS int BEGIN ATOMIC SELECT 1;\nEND;\nEND;"},

		{"dollar quote", "SELECT |$$a(b$$", "SELECT «$$»a(b«$$»"},
		{"dollar quote's end", "SELECT $q$a\n$$\n$q$|", "SELECT «$q$»a\n$$\n«$q$»"},
		{"empty dollar quote", "SELECT $$|$$", "SELECT «$$»«$$»"},
		{"unclosed dollar quote", "SELECT $$|a", "SELECT $$a"},
		{"caret in a dollar string", "SELECT $$(|)$$", "SELECT $$()$$"},
		{"paren around a body", "DO (| $$ ) $$)", "DO «(» $$ ) $$«)»"},
		{"another language", "CREATE FUNCTION f() RETURNS int LANGUAGE plpython3u AS $$|\nreturn (1)\n$$",
			"CREATE FUNCTION f() RETURNS int LANGUAGE plpython3u AS «$$»\nreturn (1)\n«$$»"},
		{"body", "DO $$|\nBEGIN\nEND\n$$;", "DO «$$»\nBEGIN\nEND\n«$$»;"},
		{"block in a body", "BEGIN;\nDO $$\nBEGIN\nNULL;\nEND|\n$$;\nEND;", "BEGIN;\nDO $$\n«BEGIN»\nNULL;\n«END»\n$$;\nEND;"},
		{"sql body", "CREATE FUNCTION f() RETURNS int LANGUAGE sql AS $$\nSELECT (1);\nSELECT CASE WHEN a THEN 1 END|\n$$",
			"CREATE FUNCTION f() RETURNS int LANGUAGE sql AS $$\nSELECT (1);\nSELECT «CASE» WHEN a THEN 1 «END»\n$$"},
		{"not into a body", "SELECT (|1 DO $$ ) $$", "SELECT (1 DO $$ ) $$"},
		{"string left open by its body", "DO $$ $q$ $$; DO $$ $q$|(a$q$ $$", "DO $$ $q$ $$; DO $$ «$q$»(a«$q$» $$"},
		{"not out of a body", "DO $$ BEGIN| $$; END", "DO $$ BEGIN $$; END"},
	} {
		if got := markPairs(t, PairAt, c.in); got != c.want {
			t.Errorf("%s: %q\n got %q\nwant %q", c.name, c.in, got, c.want)
		}
	}
}

// A PL/pgSQL body's blocks, alone in New Function's editor and between a DO's
// dollar quotes.
func TestPairAtInPLpgSQL(t *testing.T) {
	alone := BodyPairAt(func() string { return "plpgsql" })
	for _, c := range []pairExample{
		{"block", "BEGIN|\n  NULL;\nEND;", "«BEGIN»\n  NULL;\n«END»;"},
		{"after declarations", "DECLARE\n  a int := 1;\nBEGIN\nEND|", "DECLARE\n  a int := 1;\n«BEGIN»\n«END»"},
		{"unfinished declaration", "DECLARE a int\nBEGIN NULL; END|", "DECLARE a int\n«BEGIN» NULL; «END»"},
		{"nested block", "BEGIN\nBEGIN\nEND;\nE|ND", "«BEGIN»\nBEGIN\nEND;\n«END»"},
		{"handler", "BEGIN| NULL; EXCEPTION WHEN others THEN IF a THEN NULL; END IF; END", "«BEGIN» NULL; EXCEPTION WHEN others THEN IF a THEN NULL; END IF; «END»"},
		{"end with a label", "<<l>> BEGIN| NULL; END l;", "<<l>> «BEGIN» NULL; «END» l;"},
		{"if", "BEGIN IF| a THEN NULL; ELSIF b THEN NULL; ELSE NULL; END IF; END", "BEGIN «IF» a THEN NULL; ELSIF b THEN NULL; ELSE NULL; «END» IF; END"},
		{"if in an else", "IF a THEN NULL; ELSE IF b THEN NULL; END| IF; END IF;", "IF a THEN NULL; ELSE «IF» b THEN NULL; «END» IF; END IF;"},
		{"end if over lines", "IF a THEN NULL; END| -- c\nIF;", "«IF» a THEN NULL; «END» -- c\nIF;"},
		{"if exists", "BEGIN DROP TABLE IF| EXISTS t; END", "BEGIN DROP TABLE IF EXISTS t; END"},
		{"if exists in an if", "IF a THEN DROP TABLE IF EXISTS t; END| IF;", "«IF» a THEN DROP TABLE IF EXISTS t; «END» IF;"},
		{"the IF of END IF", "IF a THEN NULL; END IF|;", "IF a THEN NULL; END IF;"},
		{"loop", "LOOP| EXIT WHEN a; END LOOP;", "«LOOP» EXIT WHEN a; «END» LOOP;"},
		{"for", "FOR i IN 1..CASE WHEN a THEN 2 END LOOP| NULL; END LOOP;", "FOR i IN 1..CASE WHEN a THEN 2 END «LOOP» NULL; «END» LOOP;"},
		{"for over a query", "FOR r IN SELECT 1 LOOP NULL; END| LOOP l;", "FOR r IN SELECT 1 «LOOP» NULL; «END» LOOP l;"},
		{"while", "WHILE (a) LOOP IF b THEN NULL; END IF; EN|D LOOP;", "WHILE (a) «LOOP» IF b THEN NULL; END IF; «END» LOOP;"},
		{"case statement", "CASE| a WHEN 1 THEN x := CASE WHEN b THEN 1 END; ELSE NULL; END CASE;", "«CASE» a WHEN 1 THEN x := CASE WHEN b THEN 1 END; ELSE NULL; «END» CASE;"},
		{"case expression", "x := CASE| WHEN b THEN 1 ELSE 2 END;", "x := «CASE» WHEN b THEN 1 ELSE 2 «END»;"},
		{"case in a condition", "IF (CASE WHEN a THEN b END|) THEN NULL; END IF;", "IF («CASE» WHEN a THEN b «END») THEN NULL; END IF;"},
		{"if around a case", "IF| (CASE WHEN a THEN b END) THEN NULL; END IF;", "«IF» (CASE WHEN a THEN b END) THEN NULL; «END» IF;"},
		{"merge", "BEGIN MERGE INTO t USING s ON a WHEN MATCHED THEN DELETE; END|", "«BEGIN» MERGE INTO t USING s ON a WHEN MATCHED THEN DELETE; «END»"},
		{"column named begin", "BEGIN| SELECT begin FROM t; END", "«BEGIN» SELECT begin FROM t; «END»"},
		{"directive", "#variable_conflict use_column\nBEGIN| END", "#variable_conflict use_column\n«BEGIN» «END»"},
		{"missing semicolon", "BEGIN RETURN 1 END|", "«BEGIN» RETURN 1 «END»"},
		{"unfinished if", "BEGIN| IF a THEN NULL; END;", "«BEGIN» IF a THEN NULL; «END»;"},
		{"END LOOP past an unfinished if", "LOOP| IF a THEN NULL; END LOOP;", "«LOOP» IF a THEN NULL; «END» LOOP;"},
		{"END IF does not leave its block", "IF a THEN BEGIN NULL; END| IF;", "IF a THEN BEGIN NULL; END IF;"},
		{"unclosed paren in a condition", "IF (|a THEN x := (1); END IF;", "IF (a THEN x := (1); END IF;"},
		{"not across a statement", "x := (|1; y := 2);", "x := (1; y := 2);"},
		{"string in the body", "EXECUTE $q$|IF ($q$;", "EXECUTE «$q$»IF («$q$»;"},
		{"string's end over lines", "EXECUTE $q$\nIF (\n|$q$;", "EXECUTE «$q$»\nIF (\n«$q$»;"},
		{"atomic", "BEGIN CREATE FUNCTION f() RETURNS int BEGIN| ATOMIC SELECT 1; END; END", "BEGIN CREATE FUNCTION f() RETURNS int «BEGIN» ATOMIC SELECT 1; «END»; END"},
	} {
		if got := markPairs(t, alone, c.in); got != c.want {
			t.Errorf("%s: %q\n got %q\nwant %q", c.name, c.in, got, c.want)
		}
		const head, tail = "DO $body$\n", "\n$body$;\nSELECT 1;"
		if got, want := markPairs(t, PairAt, head+c.in+tail), head+c.want+tail; got != want {
			t.Errorf("%s, in a DO: %q\n got %q\nwant %q", c.name, c.in, got, want)
		}
	}
}

// The language decides what an editor holding a body alone pairs.
func TestBodyPairAtLanguage(t *testing.T) {
	for lang, want := range map[string]string{
		"plpgsql":    "«BEGIN» (1); «END»",
		"sql":        "BEGIN (1); END",
		"plpython3u": "BEGIN (1); END",
	} {
		if got := markPairs(t, BodyPairAt(func() string { return lang }), "BEGIN| (1); END"); got != want {
			t.Errorf("%s: got %q, want %q", lang, got, want)
		}
	}
	other := BodyPairAt(func() string { return "plpython3u" })
	if got := markPairs(t, other, "(|1)"); got != "(1)" {
		t.Errorf("plpython3u marks %q", got)
	}
}

// FuzzPairAt checks that pairing is mutual — the partner's partner is the token
// itself, wherever the search for each starts — and that only tokens of
// opposite sense pair.
func FuzzPairAt(f *testing.F) {
	for _, s := range []string{
		"SELECT (CASE WHEN a[1] THEN (2) END);\n)(][ CASE (\n;END",
		"CREATE FUNCTION f() RETURNS int BEGIN ATOMIC SELECT CASE (CASE) END;\nSELECT 1;\nEND;\nEND",
		"BEGIN ATOMIC\n;BEGIN ATOMIC\n;END;\nEND;\nt.BEGIN ATOMIC;\nEND",
		"DO $$\n<<l>> DECLARE x int;\nBEGIN IF a THEN LOOP CASE x WHEN 1 THEN\nNULL; END CASE; END\nLOOP; END IF; END $$;\n(1)",
		"DO $$ BEGIN EXECUTE $q$ (\n $q$; EXECUTE $x$ $$; END $x$ $$ $$",
		"#x\nBEGIN FOR i IN 1..2 LOOP END LOOP; EXCEPTION WHEN a THEN END",
		"SELECT $$a\n$$, $a$\n$$ ( $a$; $$",
	} {
		f.Add(s, false)
		f.Add(s, true)
	}
	f.Fuzz(func(t *testing.T, text string, body bool) {
		if len(text) > 400 {
			return
		}
		lang := sqltext.LangSQL
		if body {
			lang = sqltext.LangPLpgSQL
		}
		doc := docOf(runesOf(strings.Split(text, "\n")...))
		kinds := map[editor.PairSpan]pairKind{}
		for row := range doc.Len() {
			pairTokens(doc, row, stateAt(doc, row), lang, func(p pairToken) { kinds[p.span] = p.kind })
		}
		for row := range doc.Len() {
			for col := range len(doc.Line(row)) + 1 {
				spans := pairIn(doc, row, col, lang)
				if spans == nil {
					continue
				}
				at, partner := spans[0], spans[1]
				if at.Row != row || col < at.Start || col > at.Start+at.Len {
					t.Fatalf("%q at %d,%d: caret does not touch %v", text, row, col, at)
				}
				if kinds[at].closer() == kinds[partner].closer() {
					t.Fatalf("%q at %d,%d: %v and %v are both openers or both closers", text, row, col, at, partner)
				}
				if back, ok := partnerOf(doc, partner, lang); !ok || back != at {
					t.Fatalf("%q: %v pairs with %v, which pairs with %v (%v)", text, at, partner, back, ok)
				}
			}
		}
	})
}

// A caret deep in a long script reads its own statement, not the script; a body
// spanning all of it is the worst case. Both run in a Draw.
func BenchmarkPairAt20k(b *testing.B) {
	lines := strings.Repeat("SELECT (a + 1) AS b, CASE WHEN c = 'x' THEN 1 END FROM app.t;\n", 20000)
	for _, c := range []struct{ name, text string }{
		{"statement", lines + "SELECT 1\n)END;"},
		{"body", "DO $$\nBEGIN\n" + lines + "END $$;"},
	} {
		b.Run(c.name, func(b *testing.B) {
			doc := docOf(runesOf(strings.Split(c.text, "\n")...))
			stateAt(doc, doc.Len()-1)
			for b.Loop() {
				PairAt(doc, doc.Len()-1, 1)
			}
		})
	}
}
