package covdb

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"strings"
)

// SchemaColumn is one column of a table or view of the coverage map.
type SchemaColumn struct {
	Name string `json:"name"`
	Type string `json:"type"`
}

// SchemaObject is one table or view of the coverage map with its columns in declaration order.
type SchemaObject struct {
	Name    string         `json:"name"`
	Columns []SchemaColumn `json:"columns"`
}

// SchemaInfo lists the tables and views that `pwcov db query --sql` can read.
type SchemaInfo struct {
	SchemaVersion   int            `json:"schemaVersion"`
	Command         string         `json:"command"`
	DBSchemaVersion int            `json:"dbSchemaVersion"`
	Tables          []SchemaObject `json:"tables"`
	Views           []SchemaObject `json:"views"`
}

// LoadSchema reads the tables and views (with their columns) from the coverage map itself,
// so the listing always matches the file being queried. The internal tables that SQLite
// creates for the full-text index (test_search_*) are left out.
func LoadSchema(db *sql.DB) (*SchemaInfo, error) {
	info := &SchemaInfo{
		SchemaVersion: QuerySchemaVersion,
		Command:       "db schema",
		Tables:        []SchemaObject{},
		Views:         []SchemaObject{},
	}
	if err := db.QueryRow(`PRAGMA user_version`).Scan(&info.DBSchemaVersion); err != nil {
		return nil, err
	}

	rows, err := db.Query(`SELECT type, name FROM sqlite_master WHERE type IN ('table', 'view') AND name NOT LIKE 'sqlite_%' ORDER BY type, name`)
	if err != nil {
		return nil, err
	}
	type object struct{ kind, name string }
	var objects []object
	for rows.Next() {
		var o object
		if err := rows.Scan(&o.kind, &o.name); err != nil {
			rows.Close()
			return nil, err
		}
		objects = append(objects, o)
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}

	for _, o := range objects {
		if strings.HasPrefix(o.name, "test_search_") {
			continue
		}
		cols, err := loadColumns(db, o.name)
		if err != nil {
			return nil, err
		}
		so := SchemaObject{Name: o.name, Columns: cols}
		if o.kind == "view" {
			info.Views = append(info.Views, so)
		} else {
			info.Tables = append(info.Tables, so)
		}
	}
	return info, nil
}

func loadColumns(db *sql.DB, name string) ([]SchemaColumn, error) {
	// PRAGMA arguments cannot be bound: the name comes from sqlite_master and is quoted here.
	rows, err := db.Query(`PRAGMA table_info("` + strings.ReplaceAll(name, `"`, `""`) + `")`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	cols := []SchemaColumn{}
	for rows.Next() {
		var (
			cid     int
			colName string
			colType string
			notNull int
			dflt    sql.NullString
			pk      int
		)
		if err := rows.Scan(&cid, &colName, &colType, &notNull, &dflt, &pk); err != nil {
			return nil, err
		}
		cols = append(cols, SchemaColumn{Name: colName, Type: colType})
	}
	return cols, rows.Err()
}

// WriteJSON writes the schema listing as an indented JSON document.
func (s *SchemaInfo) WriteJSON(w io.Writer) error {
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	return enc.Encode(s)
}

// WriteText writes one line per table or view: the name followed by its column names.
func (s *SchemaInfo) WriteText(w io.Writer) error {
	if _, err := fmt.Fprintf(w, "coverage map schema version: %d\n", s.DBSchemaVersion); err != nil {
		return err
	}
	for _, group := range []struct {
		title   string
		objects []SchemaObject
	}{{"views", s.Views}, {"tables", s.Tables}} {
		if _, err := fmt.Fprintf(w, "\n%s:\n", group.title); err != nil {
			return err
		}
		for _, o := range group.objects {
			names := make([]string, 0, len(o.Columns))
			for _, c := range o.Columns {
				names = append(names, c.Name)
			}
			if _, err := fmt.Fprintf(w, "  %s\n    %s\n", o.Name, strings.Join(names, ", ")); err != nil {
				return err
			}
		}
	}
	return nil
}

// WriteMarkdown writes one table row per table or view.
func (s *SchemaInfo) WriteMarkdown(w io.Writer) error {
	if _, err := fmt.Fprintf(w, "Coverage map schema version: %d\n", s.DBSchemaVersion); err != nil {
		return err
	}
	for _, group := range []struct {
		title   string
		objects []SchemaObject
	}{{"View", s.Views}, {"Table", s.Tables}} {
		if _, err := fmt.Fprintf(w, "\n| %s | Columns |\n| :--- | :--- |\n", group.title); err != nil {
			return err
		}
		for _, o := range group.objects {
			names := make([]string, 0, len(o.Columns))
			for _, c := range o.Columns {
				names = append(names, "`"+c.Name+"`")
			}
			if _, err := fmt.Fprintf(w, "| `%s` | %s |\n", o.Name, strings.Join(names, ", ")); err != nil {
				return err
			}
		}
	}
	return nil
}
