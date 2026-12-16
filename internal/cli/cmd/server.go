package cmd

import (
	"context"
	"slices"
	"strconv"
	"time"

	"github.com/radix29/pgmo"
	"github.com/radix29/pgms/internal/cli/output"
	"github.com/radix29/pgms/internal/cli/spec"
)

// ServerCommands is the server group: its node and its commands. Its
// summary names only what exists.
//
// Ported from gossms's server.go and server_info.go. gossms's server memory
// and server volumes read SQL Server's DMVs; PostgreSQL has no counterpart a
// role can read through SQL, so they are not ported. server config set/reset
// and the write gate are later work (docs/open-threads.md W15).
func ServerCommands(d Deps) []*spec.Command {
	return slices.Concat([]*spec.Command{
		{
			Path:    []string{"server"},
			Summary: "Show the server's facts and log, and list its configuration parameters",
			Class:   spec.ClassRead,
		},
		serverInfoCommand(d),
		serverLogCommand(d),
	}, serverConfigCommands(d))
}

// readAllSettings is the predefined role that shows a non-superuser the
// superuser-only parameters: the file locations, and the parameters
// pg_settings hides (pg_monitor holds it).
const readAllSettings = "pg_read_all_settings"

// recordTime is a timestamp as a record field shows it: UTC, to the
// millisecond, marked Z.
func recordTime(t time.Time) string { return t.UTC().Format("2006-01-02 15:04:05.000Z07:00") }

// --- server info ------------------------------------------------------------

func serverInfoCommand(d Deps) *spec.Command {
	return &spec.Command{
		Path:    []string{"server", "info"},
		Summary: "Show the version, recovery state, start time, uptime, connection limit and file locations",
		Description: "A record of what the server is (pgmo Server.Info): serverVersion and majorVersion as agent " +
			"context reports them, versionString (server_version, with the packager's suffix), versionNum " +
			"(server_version_num), banner (version()), inRecovery (a standby, or replaying WAL: every write is " +
			"refused), managedService (rds, aurora, azure, cloudsql, alloydb, or empty for none recognised), " +
			"clusterName, encoding, dataChecksums, maxConnections, superuserReservedConnections, startTime and " +
			"configLoadTime (the last configuration reload) in UTC, and uptimeSeconds, measured by the server's " +
			"own clock. dataDirectory, configFile and hbaFile are paths on the server's host; they need a " +
			"superuser or " + readAllSettings + ": without it they are null with one warning, and the rest of " +
			"the record stands (exit 0).",
		Options: ConnectOptions(),
		Class:   spec.ClassRead,
		Run:     d.serverInfo,
		Examples: []string{
			"pgms server info -p dev",
			"pgms server info -p dev -o json",
		},
	}
}

// versionFields is the server's version as agent context and server info
// both report it, in this order.
func versionFields(v pgmo.ServerVersion) []output.Field {
	return []output.Field{
		{Key: "serverVersion", Value: v.String()},
		{Key: "majorVersion", Value: strconv.Itoa(v.Major())},
	}
}

func (d Deps) serverInfo(ctx context.Context, inv *spec.Invocation) (*output.Result, error) {
	res := &output.Result{}
	sc, err := d.connectServer(ctx, inv, res)
	if err != nil {
		return res, err
	}
	defer sc.Close()

	info, err := sc.Server.Info(ctx)
	if err != nil {
		return res, readError(err)
	}
	path := func(key, value string) output.Field {
		return output.Field{Key: key, Value: value, Null: info.PathsHidden}
	}
	if info.PathsHidden {
		res.Warnings = append(res.Warnings, "dataDirectory, configFile and hbaFile were not read: they need a "+
			"superuser or a member of "+readAllSettings+".")
	}
	uptime := max(info.ReadTime.Sub(info.StartTime), 0)
	res.Fields = slices.Concat(versionFields(info.Version), []output.Field{
		{Key: "versionString", Value: info.VersionString},
		{Key: "versionNum", Value: strconv.Itoa(int(info.Version))},
		{Key: "banner", Value: info.Banner},
		{Key: "inRecovery", Value: boolText(info.InRecovery)},
		{Key: "managedService", Value: string(info.Managed)},
		{Key: "clusterName", Value: info.ClusterName, Null: info.ClusterName == ""},
		{Key: "encoding", Value: info.Encoding},
		{Key: "dataChecksums", Value: boolText(info.DataChecksums)},
		{Key: "maxConnections", Value: strconv.Itoa(info.MaxConnections)},
		{Key: "superuserReservedConnections", Value: strconv.Itoa(info.SuperuserReservedConnections)},
		{Key: "startTime", Value: recordTime(info.StartTime)},
		{Key: "uptimeSeconds", Value: strconv.FormatInt(int64(uptime/time.Second), 10)},
		{Key: "configLoadTime", Value: recordTime(info.ConfigLoadTime)},
		path("dataDirectory", info.DataDirectory),
		path("configFile", info.ConfigFile),
		path("hbaFile", info.HBAFile),
	})
	return res, nil
}
