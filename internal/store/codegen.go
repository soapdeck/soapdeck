package store

import (
	"crypto/rand"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"github.com/soapdeck/soapdeck/internal/codegen"
)

func (d *DB) Templates() ([]codegen.Template, error) {
	rows, err := d.db.Query(`SELECT id,name,description,syntax,extension,template,enabled FROM codegen_templates ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []codegen.Template{}
	for rows.Next() {
		var t codegen.Template
		if err := rows.Scan(&t.ID, &t.Name, &t.Description, &t.Syntax, &t.Extension, &t.Source, &t.Enabled); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

func (d *DB) SaveTemplate(t codegen.Template) (codegen.Template, error) {
	t.Name = strings.TrimSpace(t.Name)
	if err := t.Validate(); err != nil {
		return t, err
	}
	var err error
	if t.ID == "" {
		t.ID = "custom-" + rand.Text()
		_, err = d.db.Exec(`INSERT INTO codegen_templates(id,name,description,syntax,extension,template,enabled) VALUES(?,?,?,?,?,?,?)`, t.ID, t.Name, t.Description, t.Syntax, t.Extension, t.Source, t.Enabled)
	} else {
		err = d.db.QueryRow(`UPDATE codegen_templates SET name=?,description=?,syntax=?,extension=?,template=?,enabled=?,updated_at=CURRENT_TIMESTAMP WHERE id=? RETURNING id`, t.Name, t.Description, t.Syntax, t.Extension, t.Source, t.Enabled, t.ID).Scan(&t.ID)
	}
	if err != nil && strings.Contains(err.Error(), "UNIQUE constraint failed") {
		return t, fmt.Errorf("a template named %q already exists", t.Name)
	}
	return t, err
}

func (d *DB) DeleteTemplate(id string) error {
	return d.db.QueryRow(`DELETE FROM codegen_templates WHERE id=? RETURNING id`, id).Scan(&id)
}

// Projects-only MCP sessions have no database and still support built-in languages.
func (d *DB) Languages() ([]codegen.Lang, error) {
	out := append([]codegen.Lang(nil), codegen.Langs...)
	if d == nil {
		return out, nil
	}
	rows, err := d.db.Query(`SELECT id,name,syntax FROM codegen_templates WHERE enabled=1 ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var l codegen.Lang
		if err := rows.Scan(&l.ID, &l.Label, &l.Syntax); err != nil {
			return nil, err
		}
		out = append(out, l)
	}
	return out, rows.Err()
}

func (d *DB) Generate(in codegen.Input) (*codegen.Output, error) {
	if d == nil || !strings.HasPrefix(in.Lang, "custom-") {
		return codegen.Generate(in)
	}
	t := codegen.Template{ID: in.Lang}
	err := d.db.QueryRow(`SELECT syntax,template FROM codegen_templates WHERE id=? AND enabled=1`, in.Lang).Scan(&t.Syntax, &t.Source)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("unknown or disabled template")
	}
	if err != nil {
		return nil, err
	}
	return t.Render(in)
}
