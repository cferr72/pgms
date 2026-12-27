package tui

import (
	"context"

	"github.com/radix29/pgmo"
	"github.com/radix29/tuikit/propsheet"
)

// foreign_options.go is the Options page of a foreign server and a user
// mapping (OPTIONS of CREATE and ALTER SERVER / USER MAPPING): the Parameters
// page's list editor (prop_parameters.go) over the wrapper's options. A name
// is written as typed, case and all; the wrapper's validator checks it. Every
// edit goes in one statement: the validator sees its options together.

// sameOptionName compares option names as the server does: exactly.
func sameOptionName(a, b string) bool { return a == b }

// optionsSpec is the list editor's spec over a foreign object's options;
// secret is pgmo.IsSecretOption for a user mapping, nil for a server, whose
// options every role reads.
func optionsSpec(options []pgmo.ParameterSetting, secret func(string) bool, note string) paramsSpec {
	return paramsSpec{
		settings: map[string][]pgmo.ParameterSetting{"": options},
		noun:     "option",
		minRows:  6,
		heading:  "Wrapper options",
		sameName: sameOptionName,
		secret:   secret,
		note:     note,
	}
}

// optionsForm is a Properties sheet's Options page over the stored options;
// alter writes the edits in one ALTER.
func optionsForm(options []pgmo.ParameterSetting, secret func(string) bool, note string,
	alter func(ctx context.Context, c pgmo.OptionChanges) error) (*propsheet.Form, propApply) {
	spec := optionsSpec(options, secret, note)
	spec.write = func(ctx context.Context, resets, sets []*paramEdit) error {
		return alter(ctx, optionChanges(resets, sets))
	}
	return parametersForm(spec)
}

// optionChanges is the page's edits as ALTER … OPTIONS writes them: DROP the
// removed, SET the changed, ADD the new.
func optionChanges(resets, sets []*paramEdit) pgmo.OptionChanges {
	var c pgmo.OptionChanges
	for _, e := range resets {
		c.Drop = append(c.Drop, e.name)
	}
	for _, e := range sets {
		p := pgmo.ParameterSetting{Name: e.name, Value: e.cur}
		if e.IsNew {
			c.Add = append(c.Add, p)
		} else {
			c.Set = append(c.Set, p)
		}
	}
	return c
}

// newOptionsForm is a New dialog's Options page, and collect, the options
// added, in order. It runs on the UI goroutine.
func newOptionsForm(secret func(string) bool, note string) (*propsheet.Form, func() []pgmo.ParameterSetting) {
	var got []pgmo.ParameterSetting
	spec := optionsSpec(nil, secret, note)
	spec.write = func(_ context.Context, _, sets []*paramEdit) error {
		got = optionChanges(nil, sets).Add
		return nil
	}
	f, apply := parametersForm(spec)
	return f, func() []pgmo.ParameterSetting {
		// Only collects: nothing is sent, nothing fails.
		_ = apply(context.Background())
		return got
	}
}

// The notes under the Options pages.
const (
	serverOptionsNote = "The options the foreign data wrapper takes for a server; postgres_fdw's are host, port, dbname and more. " +
		"Every role can read them: a password belongs in a user mapping."
	mappingOptionsNote = "The options the foreign data wrapper takes for a user mapping; postgres_fdw's are user, password and more. " +
		"A password is sent to the server as typed, since the wrapper has to present it: the server's log holds it if it logs DDL."
	newSecretNote = "A password is masked here, and Script Changes writes a placeholder for it."
)
