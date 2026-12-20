// Package planview is a reusable TUI control that renders a parsed
// PostgreSQL EXPLAIN plan (internal/explain.Plan) as a tabbed view: a
// graphical operator plan, an expandable tree, the plan's JSON, the plan as
// EXPLAIN's text format writes it, and a current-statement node Summary. Plan
// and Tree share right-hand Node Properties. A native tuikit TabGroup
// hosts the shared operator child, the JSON and Text editors and the Summary
// grid; PlanView retains plan data and node identity. gossms's planview, its
// SQL Server parts (live query statistics, missing indexes) left out.
//
// PlanView knows nothing about pgms' App: like every tuikit control it talks
// outward only through callbacks and getters, so it embeds in a query panel or
// a standalone panel.
package planview
