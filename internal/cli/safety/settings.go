package safety

import (
	"github.com/radix29/pgms/internal/cli/spec"
	"github.com/radix29/pgms/internal/sqltext"
)

// settings.go classifies a change of a setting, by SET, RESET or set_config: it
// reads, as gossms's EXECUTE AS and SET options do, but for the settings
// changeSetting names.

// setStatement classifies SET.
func setStatement(st *Statement, toks []token) {
	st.Class = spec.ClassRead
	i := 1
	if i < len(toks) && (toks[i].is("SESSION") || toks[i].is("LOCAL")) && !(i+1 < len(toks) && toks[i+1].is("AUTHORIZATION")) {
		i++
	}
	if i >= len(toks) || !toks[i].isName() {
		return
	}
	name := toks[i]
	st.Object = sqltext.LowerASCII(name.name())
	if name.unread {
		st.Object = name.raw
		unreadSetting(st, name)
		return
	}
	if name.is("TRANSACTION") || name.is("CHARACTERISTICS") {
		// SET TRANSACTION …, SET SESSION CHARACTERISTICS AS TRANSACTION ….
		for j := i + 1; j+1 < len(toks); j++ {
			if toks[j].is("READ") && toks[j+1].is("WRITE") {
				st.raise(spec.ClassWrite, "READ WRITE "+liftsReadOnly)
			}
		}
		return
	}
	// SET name TO value, SET name = value; DEFAULT is what the session began
	// with.
	on := i+2 < len(toks) && (toks[i+2].is("DEFAULT") || isOn(toks[i+2]))
	changeSetting(st, st.Object, on, "")
}

// resetStatement classifies RESET. RESET ALL reads: it returns a read run's
// session to read-only.
func resetStatement(st *Statement, toks []token) {
	st.Class = spec.ClassRead
	if len(toks) < 2 || !toks[1].isName() {
		return
	}
	if toks[1].unread {
		unreadSetting(st, toks[1])
		return
	}
	changeSetting(st, toks[1].name(), true, "")
}

// setConfig classifies a set_config(name, value, is_local) by its arguments,
// args being the tokens between its parentheses.
func setConfig(st *Statement, args []token, line int) {
	if len(args) < 2 || !args[0].isLiteral() || !args[1].punct(",") {
		st.raise(spec.ClassWrite, "set_config of a setting whose name is not a literal"+at(line))
		return
	}
	if args[0].unread {
		unreadSetting(st, args[0])
		return
	}
	on := len(args) > 3 && isOn(args[2]) && args[3].punct(",")
	changeSetting(st, args[0].word, on, at(line))
}

// changeSetting raises st for the settings that do more than set the session:
// session_replication_role, which switches off triggers and foreign-key
// enforcement, is administration; standard_conforming_strings, unless on says
// it is turned on, changes where a literal ends, so what follows is SQL the
// classifier cannot see; and the two that make a transaction read-only, which
// the session of a read run is held by. The server compares setting names in any ASCII case,
// quoted ones too. where ends the reason: a call's line.
func changeSetting(st *Statement, name string, on bool, where string) {
	switch {
	case sqltext.EqualFoldASCII(name, "session_replication_role"):
		st.raise(spec.ClassAdmin, "session_replication_role switches off triggers and foreign-key checks"+where)
	case sqltext.EqualFoldASCII(name, "standard_conforming_strings") && !on:
		st.Flags |= FlagDynamic
		st.raise(spec.ClassWrite, "with standard_conforming_strings off the classifier cannot tell where a literal ends"+where)
	case sqltext.EqualFoldASCII(name, "transaction_read_only"), sqltext.EqualFoldASCII(name, "default_transaction_read_only"):
		st.raise(spec.ClassWrite, sqltext.LowerASCII(name)+" "+liftsReadOnly+where)
	}
}

// liftsReadOnly ends the reason of a change to what holds a read run.
const liftsReadOnly = "can lift the read-only session a read runs on"

func unreadSetting(st *Statement, t token) {
	st.raise(spec.ClassAdmin, "setting "+t.raw+"'s name cannot be read"+at(t.line))
}

// isOn reports whether t is a boolean setting's value for on, spelled in full.
func isOn(t token) bool {
	if t.raw == "1" {
		return true
	}
	if t.unread || !t.isName() && !t.isLiteral() {
		return false
	}
	for _, v := range []string{"on", "true", "yes", "1"} {
		if sqltext.EqualFoldASCII(t.word, v) {
			return true
		}
	}
	return false
}
