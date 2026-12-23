// Package sqledit is what makes a tuikit editor.Editor a PostgreSQL editor:
// the syntax highlighter, the line-state cache behind it, Ctrl+Enter's
// select-the-statement-at-the-cursor, the smart-indent rule, the paired tokens
// marked at the caret, the word rules completion uses and which tabs are data.
// Each is plugged into the Editor through its generic hooks (SetHighlighter,
// editor.LineStateAt, SelectRange, SetIndentRule, SetPairFinder, SetWordStart,
// SetCompletionTrigger, SetTabExpansion), so tuikit knows no SQL.
//
// All of it lexes with internal/sqltext, pgms's one PostgreSQL lexer
// (docs/decisions.md § PostgreSQL lexing), so a dollar-quoted body is one
// string token here as it is to the executor and Ctrl+Enter; only the
// highlighter and the paired tokens look inside a routine's body. Completion
// itself — what to offer — is sqlparse plus the app's provider; this package
// only says where a name starts.
//
// Adapted from gossms internal/tui/sqledit at 1613e24866d7: the shape carries
// over; the keyword set (keywords.go) is the server's, and '"' is the only
// sigil that opens completion.
//
//   - highlighter.go — Highlighter, BodyHighlighter, LineState and the keyword
//     test
//   - body.go        — the line state that lexes inside a routine's body
//   - pairs.go       — PairAt, BodyPairAt: the bracket, dollar quote or block
//     keyword at the caret and its partner
//   - keywords.go    — the keyword, type and aggregate names it colours, and
//     PL/pgSQL's keywords
//   - editor.go      — Configure, CompletionTrigger, IndentRule,
//     SelectStatementAtCursor, SelectStatementAt
//   - tabs.go        — TabData: literals and COPY rows, whose tabs are kept
package sqledit
