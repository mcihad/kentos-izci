package db

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// High-volume tables are stored in daily RANGE partitions on received_at
// (UTC days) named <table>_pYYYYMMDD. Creating them ahead of time keeps
// inserts off the default partition; dropping whole partitions makes
// retention cheap.

// PartitionedTable is a table with daily partitions.
type PartitionedTable struct {
	Name string
	// Compressed is the column stored with lz4.
	Compressed string
}

// Tables with daily partitions.
var (
	EventsTable        = PartitionedTable{"events", "payload"}
	TraceRequestsTable = PartitionedTable{"trace_requests", ""}
	TraceSpansTable    = PartitionedTable{"trace_spans", "spans"}
	KeptSpansTable     = PartitionedTable{"trace_spans_kept", "spans"}
	LogsTable          = PartitionedTable{"logs", "attributes"}
	RecentLogsTable    = PartitionedTable{"logs_recent", "attributes"}
)

// partitionedTables lists every table with daily partitions.
var partitionedTables = []PartitionedTable{EventsTable, TraceRequestsTable, TraceSpansTable, KeptSpansTable, LogsTable, RecentLogsTable}

// Partition is one daily partition of a table.
type Partition struct {
	Name string
	Day  time.Time // UTC midnight of the covered day
}

// PartitionName returns the events partition covering day.
func PartitionName(day time.Time) string { return EventsTable.partition(day) }

func (t PartitionedTable) partition(day time.Time) string {
	return t.Name + "_p" + day.UTC().Format("20060102")
}

func truncateDay(t time.Time) time.Time {
	t = t.UTC()
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)
}

// EnsureAllPartitions creates the daily partitions covering [from, to] of
// every partitioned table and returns the names it created.
func (d *DB) EnsureAllPartitions(ctx context.Context, from, to time.Time) ([]string, error) {
	var created []string
	for _, t := range partitionedTables {
		names, err := d.EnsurePartitions(ctx, t, from, to)
		created = append(created, names...)
		if err != nil {
			return created, err
		}
	}
	return created, nil
}

// EnsureEventPartitions is EnsurePartitions for the events.
func (d *DB) EnsureEventPartitions(ctx context.Context, from, to time.Time) ([]string, error) {
	return d.EnsurePartitions(ctx, EventsTable, from, to)
}

// EnsurePartitions creates the daily partitions of a table covering
// [from, to] that do not exist yet and returns the names it created.
func (d *DB) EnsurePartitions(ctx context.Context, table PartitionedTable, from, to time.Time) ([]string, error) {
	existing, err := d.ListPartitions(ctx, table)
	if err != nil {
		return nil, err
	}
	have := make(map[string]bool, len(existing))
	for _, p := range existing {
		have[p.Name] = true
	}

	var created []string
	for day := truncateDay(from); !day.After(truncateDay(to)); day = day.AddDate(0, 0, 1) {
		name := table.partition(day)
		if have[name] {
			continue
		}
		ident := pgx.Identifier{name}.Sanitize()
		stmt := fmt.Sprintf(
			`CREATE TABLE IF NOT EXISTS %s PARTITION OF %s FOR VALUES FROM ('%s') TO ('%s')`,
			ident, pgx.Identifier{table.Name}.Sanitize(), day.Format(time.RFC3339), day.AddDate(0, 0, 1).Format(time.RFC3339))
		if _, err := d.Pool.Exec(ctx, stmt); err != nil {
			return created, fmt.Errorf("create partition %s: %w", name, err)
		}
		// Column compression is set on the parent; repeat it on the partition
		// so the setting does not depend on inheritance rules.
		if table.Compressed != "" {
			if _, err := d.Pool.Exec(ctx, fmt.Sprintf(`ALTER TABLE %s ALTER COLUMN %s SET COMPRESSION lz4`,
				ident, pgx.Identifier{table.Compressed}.Sanitize())); err != nil {
				return created, fmt.Errorf("set compression on %s: %w", name, err)
			}
		}
		created = append(created, name)
	}
	return created, nil
}

// ListEventPartitions is ListPartitions for the events.
func (d *DB) ListEventPartitions(ctx context.Context) ([]Partition, error) {
	return d.ListPartitions(ctx, EventsTable)
}

// ListPartitions returns the daily partitions of a table, oldest first. The
// default partition is not included.
func (d *DB) ListPartitions(ctx context.Context, table PartitionedTable) ([]Partition, error) {
	rows, err := d.Pool.Query(ctx, `
		SELECT c.relname
		FROM pg_inherits i
		JOIN pg_class c ON c.oid = i.inhrelid
		WHERE i.inhparent = $1::regclass`, table.Name)
	if err != nil {
		return nil, fmt.Errorf("list partitions: %w", err)
	}
	names, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, fmt.Errorf("list partitions: %w", err)
	}
	var out []Partition
	for _, name := range names {
		suffix, ok := strings.CutPrefix(name, table.Name+"_p")
		if !ok {
			continue
		}
		day, err := time.Parse("20060102", suffix)
		if err != nil {
			continue
		}
		out = append(out, Partition{Name: name, Day: day})
	}
	slices.SortFunc(out, func(a, b Partition) int { return a.Day.Compare(b.Day) })
	return out, nil
}

// DropEventPartitionsBefore is DropPartitionsBefore for the events.
func (d *DB) DropEventPartitionsBefore(ctx context.Context, cutoff time.Time) ([]string, error) {
	return d.DropPartitionsBefore(ctx, EventsTable, cutoff)
}

// DropPartitionsBefore drops every daily partition of a table whose whole
// day lies before cutoff and returns the dropped names. Dropping briefly
// locks the parent table, so it runs with a lock timeout and is meant for a
// quiet hour.
func (d *DB) DropPartitionsBefore(ctx context.Context, table PartitionedTable, cutoff time.Time) ([]string, error) {
	parts, err := d.ListPartitions(ctx, table)
	if err != nil {
		return nil, err
	}
	limit := truncateDay(cutoff)
	var dropped []string
	for _, p := range parts {
		if !p.Day.AddDate(0, 0, 1).After(limit) {
			err := pgx.BeginFunc(ctx, d.Pool, func(tx pgx.Tx) error {
				if _, err := tx.Exec(ctx, `SET LOCAL lock_timeout = '5s'`); err != nil {
					return err
				}
				_, err := tx.Exec(ctx, "DROP TABLE IF EXISTS "+pgx.Identifier{p.Name}.Sanitize())
				return err
			})
			if err != nil {
				return dropped, fmt.Errorf("drop partition %s: %w", p.Name, err)
			}
			dropped = append(dropped, p.Name)
		}
	}
	return dropped, nil
}
