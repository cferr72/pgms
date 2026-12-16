package tui

import (
	"testing"

	"github.com/radix29/pgms/internal/config"
	"github.com/radix29/pgms/internal/db"
)

// A monitor's caption is the saved profile, else the host — an Azure or
// Fabric one cut to its first label (gossms ff18f68), any other whole.
func TestConnectionHeaderNamesProfileElseShortHost(t *testing.T) {
	a := newFrameApp(120, 40)
	azure := config.Connection{Host: "orders.postgres.database.azure.com", User: "alice"}
	if got := connectionHeader(a, &db.ServerConn{Opts: azure}).Instance; got != "orders" {
		t.Errorf("Azure host with no profile: %q, want %q", got, "orders")
	}
	plain := config.Connection{Host: "db1.example.com", Port: 5433, User: "alice"}
	if got := connectionHeader(a, &db.ServerConn{Opts: plain}).Instance; got != "db1.example.com:5433" {
		t.Errorf("on-premises host: %q, want it whole", got)
	}

	azure.Profile = "Orders prod"
	a.cfg.AddOrUpdate(azure)
	if got := connectionHeader(a, &db.ServerConn{Opts: azure}).Instance; got != "Orders prod" {
		t.Errorf("saved Azure connection: %q, want its profile", got)
	}
}
