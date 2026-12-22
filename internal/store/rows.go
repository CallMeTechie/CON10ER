package store

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/callmetechie/con10er/internal/config"
)

// Generic row access for the Komplettsicherung (0.7.0): whole rows of the
// tables of a tenant are written into a backup file and put back, whatever
// columns a table has in this release. Values are normalised to string,
// int64, float64, bool, []byte or nil by the declared column type, so a
// file written on SQLite can be read into PostgreSQL and the other way
// round.

// ColumnKind is the normalised type of a column.
type ColumnKind int

// Column kinds.
const (
	ColText ColumnKind = iota
	ColInt
	ColReal
	ColBool
	ColBlob
)

// Column describes a column of a table.
type Column struct {
	Name     string
	Kind     ColumnKind
	NotNull  bool
	Default  bool
	Position int
}

// Row is one row: column name to value (string, int64, float64, bool,
// []byte or nil).
type Row map[string]any

var identRE = regexp.MustCompile(`^[a-z_][a-z0-9_]{0,62}$`)

// columnCache maps driver+table to its columns.
var columnCache sync.Map

func kindOf(declared string) ColumnKind {
	t := strings.ToUpper(declared)
	switch {
	case strings.Contains(t, "BOOL"):
		return ColBool
	case strings.Contains(t, "INT"), strings.Contains(t, "SERIAL"):
		return ColInt
	case strings.Contains(t, "REAL"), strings.Contains(t, "FLOAT"), strings.Contains(t, "DOUBLE"), strings.Contains(t, "NUMERIC"):
		return ColReal
	case strings.Contains(t, "BLOB"), strings.Contains(t, "BYTEA"):
		return ColBlob
	}
	return ColText
}

// Columns returns the columns of a table in order.
func (d *DB) Columns(ctx context.Context, table string) ([]Column, error) {
	if !identRE.MatchString(table) {
		return nil, fmt.Errorf("invalid table %q", table)
	}
	key := d.Driver + "/" + table
	if v, ok := columnCache.Load(key); ok {
		return v.([]Column), nil
	}
	var out []Column
	if d.Driver == config.DriverPostgres {
		rows, err := d.QueryContext(ctx, `SELECT column_name, data_type, is_nullable, column_default IS NOT NULL, ordinal_position
			FROM information_schema.columns WHERE table_schema = current_schema() AND table_name = $1 ORDER BY ordinal_position`, table)
		if err != nil {
			return nil, err
		}
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			var c Column
			var typ, nullable string
			if err := rows.Scan(&c.Name, &typ, &nullable, &c.Default, &c.Position); err != nil {
				return nil, err
			}
			c.Kind, c.NotNull = kindOf(typ), nullable == "NO"
			out = append(out, c)
		}
		if err := rows.Err(); err != nil {
			return nil, err
		}
	} else {
		rows, err := d.QueryContext(ctx, `SELECT name, type, "notnull", dflt_value IS NOT NULL, cid FROM pragma_table_info(?) ORDER BY cid`, table)
		if err != nil {
			return nil, err
		}
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			var c Column
			var typ string
			var notNull int
			if err := rows.Scan(&c.Name, &typ, &notNull, &c.Default, &c.Position); err != nil {
				return nil, err
			}
			c.Kind, c.NotNull = kindOf(typ), notNull != 0
			out = append(out, c)
		}
		if err := rows.Err(); err != nil {
			return nil, err
		}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("table %q not found", table)
	}
	columnCache.Store(key, out)
	return out, nil
}

// HasTable reports whether the table exists.
func (d *DB) HasTable(ctx context.Context, table string) bool {
	_, err := d.Columns(ctx, table)
	return err == nil
}

func normalize(v any, k ColumnKind) any {
	if v == nil {
		return nil
	}
	switch k {
	case ColBool:
		switch x := v.(type) {
		case bool:
			return x
		case int64:
			return x != 0
		case float64:
			return x != 0
		case string:
			return x == "1" || strings.EqualFold(x, "true") || x == "t"
		case []byte:
			s := string(x)
			return s == "1" || strings.EqualFold(s, "true") || s == "t"
		}
	case ColInt:
		switch x := v.(type) {
		case int64:
			return x
		case int:
			return int64(x)
		case int32:
			return int64(x)
		case float64:
			return int64(x)
		case bool:
			if x {
				return int64(1)
			}
			return int64(0)
		case json.Number:
			if n, err := x.Int64(); err == nil {
				return n
			}
			f, _ := x.Float64()
			return int64(f)
		case string:
			n, _ := strconv.ParseInt(x, 10, 64)
			return n
		case []byte:
			n, _ := strconv.ParseInt(string(x), 10, 64)
			return n
		}
	case ColReal:
		switch x := v.(type) {
		case float64:
			return x
		case float32:
			return float64(x)
		case int64:
			return float64(x)
		case json.Number:
			f, _ := x.Float64()
			return f
		case string:
			f, _ := strconv.ParseFloat(x, 64)
			return f
		case []byte:
			f, _ := strconv.ParseFloat(string(x), 64)
			return f
		}
	case ColBlob:
		switch x := v.(type) {
		case []byte:
			return slices.Clone(x)
		case string:
			return []byte(x)
		}
	default:
		switch x := v.(type) {
		case string:
			return x
		case []byte:
			return string(x)
		case int64:
			return strconv.FormatInt(x, 10)
		case float64:
			return strconv.FormatFloat(x, 'g', -1, 64)
		case bool:
			return strconv.FormatBool(x)
		case json.Number:
			return x.String()
		}
	}
	return v
}

// SelectRows returns the rows of table matching where ("" for all) with
// normalised values, ordered by the first column.
func (d *DB) SelectRows(ctx context.Context, q Querier, table, where string, args ...any) ([]Row, error) {
	cols, err := d.Columns(ctx, table)
	if err != nil {
		return nil, err
	}
	names := make([]string, len(cols))
	for i, c := range cols {
		names[i] = quoteIdent(c.Name)
	}
	query := `SELECT ` + strings.Join(names, ", ") + ` FROM ` + table
	if where != "" {
		query += ` WHERE ` + where
	}
	query += ` ORDER BY 1`
	if q == nil {
		q = d
	}
	rows, err := q.QueryContext(ctx, d.q(query), args...)
	if err != nil {
		return nil, fmt.Errorf("select %s: %w", table, err)
	}
	defer func() { _ = rows.Close() }()
	out := []Row{}
	for rows.Next() {
		vals := make([]any, len(cols))
		ptrs := make([]any, len(cols))
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		if err := rows.Scan(ptrs...); err != nil {
			return nil, err
		}
		r := Row{}
		for i, c := range cols {
			r[c.Name] = normalize(vals[i], c.Kind)
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// Querier runs queries (a *sql.DB or *sql.Tx).
type Querier interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

func quoteIdent(s string) string { return `"` + s + `"` }

// rowValues returns the columns of r that table knows, converted to its
// types. Columns the table does not know are reported in dropped.
func (d *DB) rowValues(ctx context.Context, table string, r Row) (names []string, vals []any, dropped []string, err error) {
	cols, err := d.Columns(ctx, table)
	if err != nil {
		return nil, nil, nil, err
	}
	known := map[string]bool{}
	for _, c := range cols {
		known[c.Name] = true
		v, ok := r[c.Name]
		if !ok {
			continue
		}
		v = normalize(v, c.Kind)
		if v == nil && c.NotNull && c.Default {
			continue // let the database fill in its default
		}
		if b, ok := v.(bool); ok && d.Driver != config.DriverPostgres {
			v = map[bool]int64{true: 1, false: 0}[b]
		}
		names, vals = append(names, c.Name), append(vals, v)
	}
	for n := range r {
		if !known[n] {
			dropped = append(dropped, n)
		}
	}
	slices.Sort(dropped)
	return names, vals, dropped, nil
}

// InsertRow inserts r into table and returns the columns of r the table
// does not have (dropped).
func (d *DB) InsertRow(ctx context.Context, q Querier, table string, r Row) ([]string, error) {
	_, dropped, err := d.insertRow(ctx, q, table, r, "")
	return dropped, err
}

// InsertRowIfNew inserts r unless a row with one of its unique values is
// there already, and reports whether it did. Inside a transaction use it
// instead of ignoring ErrConflict: on PostgreSQL a failed statement ends the
// whole transaction.
func (d *DB) InsertRowIfNew(ctx context.Context, q Querier, table string, r Row) (bool, error) {
	n, _, err := d.insertRow(ctx, q, table, r, " ON CONFLICT DO NOTHING")
	return n > 0, err
}

func (d *DB) insertRow(ctx context.Context, q Querier, table string, r Row, conflict string) (int64, []string, error) {
	names, vals, dropped, err := d.rowValues(ctx, table, r)
	if err != nil {
		return 0, nil, err
	}
	if len(names) == 0 {
		return 0, dropped, errors.New("empty row")
	}
	quoted := make([]string, len(names))
	for i, n := range names {
		quoted[i] = quoteIdent(n)
	}
	if q == nil {
		q = d
	}
	res, err := q.ExecContext(ctx, d.q(`INSERT INTO `+table+` (`+strings.Join(quoted, ", ")+`) VALUES (`+placeholders(len(names))+`)`+conflict), vals...)
	if isUniqueViolation(err) {
		return 0, dropped, fmt.Errorf("%w: %s: %w", ErrConflict, table, err)
	}
	if err != nil {
		return 0, dropped, fmt.Errorf("insert %s: %w", table, err)
	}
	n, err := res.RowsAffected()
	return n, dropped, err
}

// UpdateRow sets every column of r except the key columns on the row
// identified by the key columns.
func (d *DB) UpdateRow(ctx context.Context, q Querier, table string, r Row, key []string) error {
	names, vals, _, err := d.rowValues(ctx, table, r)
	if err != nil {
		return err
	}
	var sets []string
	var args []any
	for i, n := range names {
		if slices.Contains(key, n) {
			continue
		}
		sets = append(sets, quoteIdent(n)+" = ?")
		args = append(args, vals[i])
	}
	if len(sets) == 0 {
		return nil
	}
	var conds []string
	for _, k := range key {
		v, ok := r[k]
		if !ok {
			return fmt.Errorf("update %s: key %s missing", table, k)
		}
		conds = append(conds, quoteIdent(k)+" = ?")
		args = append(args, v)
	}
	if q == nil {
		q = d
	}
	_, err = q.ExecContext(ctx, d.q(`UPDATE `+table+` SET `+strings.Join(sets, ", ")+` WHERE `+strings.Join(conds, " AND ")), args...)
	if isUniqueViolation(err) {
		return fmt.Errorf("%w: %s: %w", ErrConflict, table, err)
	}
	if err != nil {
		return fmt.Errorf("update %s: %w", table, err)
	}
	return nil
}

// DeleteRows deletes the rows of table matching where.
func (d *DB) DeleteRows(ctx context.Context, q Querier, table, where string, args ...any) (int64, error) {
	if !identRE.MatchString(table) || where == "" {
		return 0, errors.New("invalid delete")
	}
	if q == nil {
		q = d
	}
	res, err := q.ExecContext(ctx, d.q(`DELETE FROM `+table+` WHERE `+where), args...)
	if err != nil {
		return 0, fmt.Errorf("delete %s: %w", table, err)
	}
	return res.RowsAffected()
}

// Placeholders returns n comma-separated placeholders.
func Placeholders(n int) string { return placeholders(n) }

// MarshalJSON writes []byte values as {"$b": base64} and keeps the other
// types.
func (r Row) MarshalJSON() ([]byte, error) {
	m := make(map[string]any, len(r))
	for k, v := range r {
		switch x := v.(type) {
		case []byte:
			m[k] = map[string]string{"$b": base64.StdEncoding.EncodeToString(x)}
		case float64:
			if math.IsNaN(x) || math.IsInf(x, 0) {
				m[k] = nil
			} else {
				m[k] = x
			}
		default:
			m[k] = v
		}
	}
	return json.Marshal(m)
}

// UnmarshalJSON reads what MarshalJSON wrote; numbers stay json.Number
// until a column type converts them.
func (r *Row) UnmarshalJSON(b []byte) error {
	dec := json.NewDecoder(strings.NewReader(string(b)))
	dec.UseNumber()
	var m map[string]any
	if err := dec.Decode(&m); err != nil {
		return err
	}
	out := make(Row, len(m))
	for k, v := range m {
		if o, ok := v.(map[string]any); ok {
			if s, ok := o["$b"].(string); ok && len(o) == 1 {
				raw, err := base64.StdEncoding.DecodeString(s)
				if err != nil {
					return err
				}
				out[k] = raw
				continue
			}
		}
		out[k] = v
	}
	*r = out
	return nil
}

// Str returns a text value ("" for nil or other types).
func (r Row) Str(col string) string {
	switch v := r[col].(type) {
	case string:
		return v
	case []byte:
		return string(v)
	case json.Number:
		return v.String()
	case int64:
		return strconv.FormatInt(v, 10)
	}
	return ""
}

// Int returns an integer value (0 for nil).
func (r Row) Int(col string) int64 {
	if v, ok := normalize(r[col], ColInt).(int64); ok {
		return v
	}
	return 0
}

// Bytes returns a blob value.
func (r Row) Bytes(col string) []byte {
	switch v := r[col].(type) {
	case []byte:
		return v
	case string:
		return []byte(v)
	}
	return nil
}

// Clone copies the row (values are shared except []byte).
func (r Row) Clone() Row {
	out := make(Row, len(r))
	for k, v := range r {
		if b, ok := v.([]byte); ok {
			v = slices.Clone(b)
		}
		out[k] = v
	}
	return out
}
