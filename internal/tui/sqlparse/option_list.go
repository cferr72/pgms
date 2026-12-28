package sqlparse

// option_list.go reads the parenthesised option lists of a statement: EXPLAIN,
// VACUUM and the like, COPY's, and the storage parameters of a WITH (...) or
// SET (...). Which options a list takes is the caller's to know. Adapted from
// gossms's option_list.go (764d120a).

// OptionOwner is what an option list belongs to.
type OptionOwner uint8

const (
	OptionsExplain      OptionOwner = iota // EXPLAIN (
	OptionsVacuum                          // VACUUM (
	OptionsAnalyze                         // ANALYZE (
	OptionsReindex                         // REINDEX (
	OptionsCluster                         // CLUSTER (
	OptionsRepack                          // REPACK (
	OptionsCopyFrom                        // COPY ... FROM ... WITH (
	OptionsCopyTo                          // COPY ... TO ... WITH (
	OptionsDropDatabase                    // DROP DATABASE d WITH (
	OptionsHashBound                       // a partition's FOR VALUES WITH (

	OptionsTable      // a table's or materialized view's WITH ( and SET (
	OptionsIndex      // an index's or a key's
	OptionsView       // a view's
	OptionsColumn     // ALTER COLUMN c SET (
	OptionsTablespace // a tablespace's
	OptionOwners      // how many there are
)

// Assigns reports a list written "name = value"; the others are "NAME value".
func (o OptionOwner) Assigns() bool { return o >= OptionsTable }

// OptionList is a position inside such a list.
type OptionList struct {
	Owner OptionOwner
	// Reset reports a RESET (...): names alone.
	Reset bool
	// Target is the relation an ALTER is about, nil in a CREATE.
	Target *FromRef
	// Method is the access method of a new index, "" for ALTER INDEX's: its
	// Target has it.
	Method string
	// Used are the options the list has ahead of the cursor; OptionNames has
	// those past it.
	Used []string
	// Name is the option the position is past, "" where one is named; Value
	// reports that its value goes here, else only the "=" can.
	Name  string
	Value bool
	// Done reports a position past an option's value.
	Done bool
}

// OptionListAt reads tokens, a statement's up to the name being typed. ok is
// false outside every option list it knows.
func OptionListAt(tokens []Token) (l OptionList, ok bool) {
	toks := unqualified(tokens)
	open := openParens(toks)
	if len(open) == 0 {
		return l, false
	}
	at := open[len(open)-1]
	if l, ok = optionOwner(toks[:at], open[:len(open)-1]); !ok {
		return l, false
	}
	items, _ := splitArgs(toks[at+1:])
	for _, item := range items[:len(items)-1] {
		if name, _ := optionName(item); name != "" {
			l.Used = append(l.Used, name)
		}
	}
	item := items[len(items)-1]
	if len(item) == 0 {
		return l, true
	}
	name, rest := optionName(item)
	if name == "" || len(toks) < len(tokens) {
		return OptionList{Owner: l.Owner, Done: true}, true
	}
	l.Name = name
	switch {
	case !l.Owner.Assigns():
		l.Value, l.Done = len(rest) == 0, len(rest) > 0
	case l.Reset, len(rest) > 1, len(rest) == 1 && rest[0].Kind != TokenOther:
		l.Done = true
	default:
		l.Value = len(rest) == 1
	}
	return l, true
}

// optionName is the name item starts with, "toast.x" as one, and what follows.
func optionName(item []Token) (string, []Token) {
	if len(item) == 0 || item[0].Kind != TokenIdent && item[0].Kind != TokenKeyword {
		return "", nil
	}
	name := aliasText(item[0])
	if len(item) >= 3 && item[1].Kind == TokenDot && item[2].Kind == TokenIdent {
		return name + "." + item[2].Text, item[3:]
	}
	return name, item[1:]
}

// OptionNames is the options of a list that after, the tokens past the name
// being typed, still has before its ')'.
func OptionNames(after []Token) []string {
	items, _ := splitArgs(after)
	var names []string
	for _, item := range items[1:] {
		if name, _ := optionName(item); name != "" {
			names = append(names, name)
		}
	}
	return names
}

// optionOwner names the owner of the list that opens after head, a statement's
// tokens; outer is the groups open around it.
func optionOwner(head []Token, outer []int) (l OptionList, ok bool) {
	if len(head) == 0 {
		return l, false
	}
	// A key or a hash partition's bound: the groups before the list's own.
	last := lastWord(head)
	if len(outer) == 0 && last == "with" && endsWith(head[:len(head)-1], "for", "values") {
		switch ddlWord(head[0]) {
		case "create", "alter":
			return OptionList{Owner: OptionsHashBound}, true
		}
	}
	if len(outer) > 0 {
		if len(outer) > 1 || last != "with" || ddlWord(head[0]) != "create" {
			return l, false
		}
		r := &ddlReader{toks: head, i: 1}
		r.skipAny("temporary", "temp", "local", "global", "unlogged")
		if !r.skip("table") || topLevel(head[:outer[0]], "as") >= 0 {
			return l, false
		}
		items, _ := splitArgs(head[outer[0]+1:])
		return keyOptions(items[len(items)-1])
	}
	whole := map[string]OptionOwner{"explain": OptionsExplain, "vacuum": OptionsVacuum, "analyze": OptionsAnalyze,
		"reindex": OptionsReindex, "cluster": OptionsCluster, "repack": OptionsRepack}
	verb := ddlWord(head[0])
	if owner, found := whole[verb]; found {
		return OptionList{Owner: owner}, len(head) == 1
	}
	r := &ddlReader{toks: head, i: 1}
	switch verb {
	case "copy":
		return copyOptions(head)
	case "create":
		return r.createOptions()
	case "alter":
		return r.alterOptions()
	case "drop":
		l.Owner = OptionsDropDatabase
		if !r.skip("database") {
			return l, false
		}
		r.skip("if", "exists")
		return l, r.name() != nil && (r.done() || r.skip("with") && r.done())
	}
	return l, false
}

// copyOptions is the owner after a COPY's file, WITH or not.
func copyOptions(head []Token) (OptionList, bool) {
	from, to := topLevel(head, "from"), topLevel(head, "to")
	at, owner := from, OptionsCopyFrom
	if to > from {
		at, owner = to, OptionsCopyTo
	}
	if at < 1 {
		return OptionList{}, false
	}
	r := &ddlReader{toks: head, i: at + 1}
	r.skip("program")
	r.i++ // the file, STDIN or STDOUT
	return OptionList{Owner: owner}, r.i == len(head) || r.skip("with") && r.done()
}

// createOptions is the owner after a CREATE's WITH.
func (r *ddlReader) createOptions() (l OptionList, ok bool) {
	if lastWord(r.toks) != "with" {
		return l, false
	}
	r.skip("or", "replace")
	r.skipAny("temporary", "temp", "local", "global", "unlogged", "unique", "recursive")
	defined := topLevel(r.toks, "as") < 0 // its query's own WITH is no option list
	switch {
	case r.skip("table"):
		l.Owner = OptionsTable
		// The server takes none for a partitioned table.
		for i := range r.toks {
			defined = defined && !startsWith(r.toks[i:], "partition", "by")
		}
	case r.skip("materialized", "view"):
		l.Owner = OptionsTable
	case r.skip("view"):
		l.Owner = OptionsView
	case r.skip("tablespace"):
		l.Owner = OptionsTablespace
	case r.skip("index"):
		l.Owner = OptionsIndex
		l.Method = indexMethod(r.toks)
		defined = topLevel(r.toks, "where") < 0
	default:
		return l, false
	}
	return l, defined
}

// indexMethod is the access method a CREATE INDEX or an EXCLUDE constraint is
// written with: the word after its USING.
func indexMethod(toks []Token) string {
	if using := topLevel(toks, "using"); using >= 0 && using+1 < len(toks) {
		return aliasText(toks[using+1])
	}
	return "btree"
}

// keyOptions is the owner after the WITH of a key's or an EXCLUDE's constraint.
func keyOptions(item []Token) (OptionList, bool) {
	key := func(word string) bool { return topLevel(item, word) >= 0 }
	return OptionList{Owner: OptionsIndex, Method: indexMethod(item)}, lastWord(item) == "with" && (key("primary") || key("unique") || key("exclude"))
}

// alterOptions is the owner after an ALTER's SET or RESET, or its new key's WITH.
func (r *ddlReader) alterOptions() (l OptionList, ok bool) {
	switch {
	case r.skip("table"), r.skip("materialized", "view"):
		l.Owner = OptionsTable
	case r.skip("view"):
		l.Owner = OptionsView
	case r.skip("index"):
		l.Owner = OptionsIndex
	case r.skip("tablespace"):
		l.Owner = OptionsTablespace
	default:
		return l, false
	}
	r.skip("if", "exists")
	r.skip("only")
	if l.Target = r.name(); l.Target == nil {
		return l, false
	}
	if !r.done() && r.toks[r.i].Kind == TokenStar {
		r.i++
	}
	parts, _ := splitArgs(r.rest())
	act := parts[len(parts)-1]
	last := lastWord(act)
	l.Reset = last == "reset"
	switch {
	case last == "with" && ddlWord(act[0]) == "add" && l.Owner == OptionsTable:
		return keyOptions(act)
	case last != "set" && last != "reset":
		return l, false
	case len(act) == 1:
		return l, true
	case ddlWord(act[0]) == "alter" && l.Owner == OptionsTable:
		l.Owner = OptionsColumn
		return l, len(act) == 3 || len(act) == 4 && ddlWord(act[1]) == "column"
	}
	return l, false
}
