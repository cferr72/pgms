package tui

import (
	"slices"
	"strings"

	"github.com/radix29/pgmo"
	"github.com/radix29/pgmo/pgsql"
	"github.com/radix29/pgms/internal/db"
	"github.com/radix29/pgms/internal/tui/sqlparse"
	"github.com/radix29/tuikit/controls/editor"
)

// completion_settings.go is the configuration parameters where SET, SHOW, RESET
// and ALTER SYSTEM, DATABASE and ROLE name one, and an enum's or boolean's
// values. sqlparse.SettingAt tells which. UI goroutine only.

// completionSettings is one server's parameters as one identity sees them,
// shared by its databases' inventories. Read the first time a position takes
// one, then again only on Ctrl+R or through a new connection.
type completionSettings struct {
	sc      *db.ServerConn // the connection the last load read through
	loading bool
	err     error
	load    latest

	list []*pgmo.Setting // by name; nil until read

	// waiters are the editors showing the loading placeholder.
	waiters []*editor.Editor
}

// completionSettingsFor is the entry of sc's server, not loading it.
func (a *App) completionSettingsFor(sc *db.ServerConn) *completionSettings {
	if a.completionParams == nil {
		a.completionParams = map[string]*completionSettings{}
	}
	key := connectionIdentity(sc)
	s := a.completionParams[key]
	if s == nil {
		s = &completionSettings{}
		a.completionParams[key] = s
	}
	return s
}

// startSettingsLoad reads s through sc in the background. The previous list
// answers until the new one lands.
func (a *App) startSettingsLoad(s *completionSettings, sc *db.ServerConn) {
	key := connectionIdentity(sc)
	s.loading, s.sc = true, sc
	ctx, seq := s.load.BeginTimeout(sc.Server.Context(), completionInventoryTimeout)
	land := func(list []*pgmo.Setting, err error) {
		if !s.load.Done(seq) || a.completionParams[key] != s {
			return
		}
		s.loading, s.err = false, err
		if err == nil {
			s.list = list
		} else if s.list == nil {
			a.setStatus("IntelliSense: no configuration parameters: " + err.Error())
		}
		waiters := s.waiters
		s.waiters = nil
		for _, ed := range waiters {
			ed.RefreshCompletion()
		}
	}
	a.safegoRepair("loading IntelliSense's configuration parameters", func() {
		if a.completionParams[key] == s {
			delete(a.completionParams, key)
		}
		s.closeWaiters()
	}, func() {
		list, err := sc.Server.Settings(ctx, pgmo.ObjectFilter{})
		a.postAndWake(func() { land(list, err) })
	})
}

// closeWaiters closes the popups left on the placeholder.
func (s *completionSettings) closeWaiters() {
	for _, ed := range s.waiters {
		ed.CloseCompletion()
	}
	s.waiters = nil
}

// reloadSettings re-reads sc's parameters if they were ever asked for.
func (a *App) reloadSettings(sc *db.ServerConn) {
	if s := a.completionParams[connectionIdentity(sc)]; s != nil && s.sc != nil {
		a.startSettingsLoad(s, sc)
	}
}

// purgeSettings drops the parameters read through sc, on disconnect.
func (a *App) purgeSettings(sc *db.ServerConn) {
	for key, s := range a.completionParams {
		if s.sc == sc || sc.IsEntra() && key == connectionIdentity(sc) {
			s.load.Abandon()
			s.closeWaiters()
			delete(a.completionParams, key)
		}
	}
}

// settings is the parameters of inv's server, starting their read when this is
// the first use. ready is false while there is no list to answer from.
func (c *sqlCompletion) settings(inv *completionInventory) (s *completionSettings, ready bool) {
	s = inv.settings
	if s == nil {
		return &completionSettings{}, true // a sign-in to renew: nothing is known
	}
	unread := s.list == nil && s.err == nil || s.sc != nil && !s.sc.IsOpen()
	if !s.loading && unread && inv.sc != nil && inv.sc.IsOpen() {
		c.app.startSettingsLoad(s, inv.sc)
	}
	if s.loading && c.ed != nil && !slices.Contains(s.waiters, c.ed) {
		s.waiters = append(s.waiters, c.ed)
	}
	return s, s.list != nil || s.err != nil
}

// settingItems is the answer for a position at of such a statement.
func (c *sqlCompletion) settingItems(pos *completionPosition, inv *completionInventory, at sqlparse.Setting) []editor.CompletionItem {
	cur := pos.cur
	switch at.Place {
	case sqlparse.SettingWords:
		if cur.MemberAccess {
			return nil
		}
		return c.keywordItems(at.Keywords, cur.Prefix, true)
	case sqlparse.SettingName:
		s, ready := c.settings(inv)
		if !ready {
			return []editor.CompletionItem{loadingCompletionItem}
		}
		var items []editor.CompletionItem
		if !cur.MemberAccess {
			items = c.keywordItems(at.Keywords, cur.Prefix, false)
		}
		return append(items, c.settingNameItems(s, cur, at.Use)...)
	case sqlparse.SettingValue:
		if cur.MemberAccess || pos.inQuote {
			return nil
		}
		s, ready := c.settings(inv)
		if !ready {
			return []editor.CompletionItem{loadingCompletionItem}
		}
		return append(settingValueItems(s, at.Name, cur.Prefix), c.keywordItems(at.Keywords, cur.Prefix, true)...)
	}
	return nil
}

// settingNameItems is the parameters use takes matching what is typed: an
// extension's after its prefix's dot too (pg_stat_statements.track).
func (c *sqlCompletion) settingNameItems(s *completionSettings, cur sqlparse.Cursor, use sqlparse.SettingUse) []editor.CompletionItem {
	class := ""
	if cur.MemberAccess {
		if len(cur.Chain) == 0 {
			return nil
		}
		class = strings.Join(cur.Chain, ".") + "."
	}
	pl := strings.ToLower(cur.Prefix)
	var items []editor.CompletionItem
	for _, st := range s.list {
		if !settingTakes(st, use) || len(st.Name) <= len(class) || !strings.EqualFold(st.Name[:len(class)], class) {
			continue
		}
		name := st.Name[len(class):]
		ok, partial := nameMatch(name, pl)
		if !ok {
			continue
		}
		detail := string(st.Type)
		if st.Unit != "" {
			detail += ", " + st.Unit
		}
		items = append(items, editor.CompletionItem{Text: settingNameText(name), Label: name, Detail: detail,
			Icon: c.icon(NodeSetting), Partial: partial})
	}
	return sortItems(items)
}

// settingTakes reports whether the server lets use have st. Checked on pg15 and
// pg18: a session sets what needs no reload, and neither do the defaults of a
// database or a role; a transaction's own three have no RESET (16+) and no place
// in a file, nor have the few that say where the files are and who writes them.
func settingTakes(st *pgmo.Setting, use sqlparse.SettingUse) bool {
	transaction := strings.HasPrefix(st.Name, "transaction_")
	session := st.Context == pgmo.ContextUser || st.Context == pgmo.ContextSuperuser
	switch use {
	case sqlparse.SettingSet:
		return session
	case sqlparse.SettingReset:
		return session && !transaction
	case sqlparse.SettingSystem:
		return st.Context != pgmo.ContextInternal && !transaction &&
			st.Name != "data_directory" && st.Name != "config_file" && st.Name != "allow_alter_system"
	}
	return true
}

// settingNameText writes a parameter's name. The server compares it without
// case, so DateStyle needs no quotes.
func settingNameText(name string) string {
	parts := strings.Split(name, ".")
	for i, p := range parts {
		if low := strings.ToLower(p); pgsql.QuoteIdent(low) != low {
			parts[i] = pgsql.QuoteIdentAlways(p)
		}
	}
	return strings.Join(parts, ".")
}

// settingValueItems is the values of the parameter name when they are a fixed
// few, in the server's order.
func settingValueItems(s *completionSettings, name, prefix string) []editor.CompletionItem {
	i := slices.IndexFunc(s.list, func(st *pgmo.Setting) bool { return strings.EqualFold(st.Name, name) })
	if i < 0 {
		return nil
	}
	values := s.list[i].EnumValues
	if s.list[i].Type == pgmo.SettingBool {
		values = []string{"on", "off"}
	}
	var full, partial []editor.CompletionItem
	for _, v := range values {
		ok, inside := nameMatch(v, strings.ToLower(prefix))
		if !ok {
			continue
		}
		it := editor.CompletionItem{Text: settingValueText(v), Label: v, Detail: detailValue, Partial: inside}
		if v == "" {
			it.Label = it.Text
		}
		if inside {
			partial = append(partial, it)
		} else {
			full = append(full, it)
		}
	}
	return append(full, partial...)
}

// settingValueText writes a value: a bare word where the grammar takes it as
// one, else a literal. ALL is a syntax error there and DEFAULT another value.
func settingValueText(v string) string {
	if v == "on" || pgsql.QuoteIdent(v) == v {
		return v
	}
	return pgsql.QuoteLiteral(v)
}
