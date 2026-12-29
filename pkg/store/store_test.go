package store

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func tableNames(t *testing.T, s *Store) []string {
	t.Helper()
	rows, err := s.db.Query("SELECT name FROM sqlite_master WHERE type = 'table' AND name NOT LIKE 'sqlite_%' ORDER BY name")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var names []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			t.Fatal(err)
		}
		names = append(names, name)
	}
	return names
}

func schemaVersion(t *testing.T, s *Store) int {
	t.Helper()
	var version int
	if err := s.db.QueryRow("PRAGMA user_version").Scan(&version); err != nil {
		t.Fatal(err)
	}
	return version
}

func TestOpenMigratesEmptyDatabase(t *testing.T) {
	s, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	want := []string{"children", "commands", "computers", "extra_minutes", "logins", "usage"}
	if got := tableNames(t, s); !slices.Equal(got, want) {
		t.Errorf("tables = %v, want %v", got, want)
	}
	if got := schemaVersion(t, s); got != len(migrations) {
		t.Errorf("schema version = %d, want %d", got, len(migrations))
	}
}

func TestOpenKeepsDataAndDoesNotMigrateAgain(t *testing.T) {
	path := filepath.Join(t.TempDir(), "screentime.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	err = s.InTx(context.Background(), func(tx *Tx) error {
		_, err := tx.AddChild("Anna")
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}

	// Migration 1 would fail with "table children already exists" if it ran again.
	s, err = Open(path)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer s.Close()
	err = s.InTx(context.Background(), func(tx *Tx) error {
		children, err := tx.Children()
		if err != nil {
			return err
		}
		if len(children) != 1 || children[0].Name != "Anna" {
			t.Errorf("children after reopen = %+v, want just Anna", children)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestOpenRefusesNewerSchema(t *testing.T) {
	path := filepath.Join(t.TempDir(), "screentime.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec("PRAGMA user_version = 999"); err != nil {
		t.Fatal(err)
	}
	_ = s.Close()

	if s, err := Open(path); err == nil {
		_ = s.Close()
		t.Error("Open accepted a database from a newer version")
	}
}

func TestOpenPathWithQuestionMarkAndHash(t *testing.T) {
	path := filepath.Join(t.TempDir(), "what?is#this", "screentime.db")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}

	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	_ = s.Close()

	if _, err := os.Stat(path); err != nil {
		t.Errorf("database not at the given path: %v", err)
	}
}

func TestLinkLoginRefusesWhatDoesNotExistOrIsInvalid(t *testing.T) {
	s, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	err = s.InTx(context.Background(), func(tx *Tx) error {
		if _, err := tx.AddChild("Anna"); err != nil {
			return err
		}
		if _, _, err := tx.AddComputer("desk"); err != nil {
			return err
		}
		for name, test := range map[string]struct {
			child, computer string
			ownBudget       []int
			want            error
		}{
			"unknown child":    {"Ben", "desk", nil, ErrNotFound},
			"unknown computer": {"Anna", "nope", nil, ErrNotFound},
			"negative budget":  {"Anna", "desk", []int{60, 60, 60, 60, 60, 60, -1}, nil},
			"short budget":     {"Anna", "desk", []int{60}, nil},
		} {
			_, err := tx.LinkLogin(test.child, test.computer, 1000, test.ownBudget)
			if err == nil || (test.want != nil && !errors.Is(err, test.want)) {
				t.Errorf("%s: err = %v, want an error matching %v", name, err, test.want)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestUpdateChildRefusesInvalidRules(t *testing.T) {
	s, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	err = s.InTx(context.Background(), func(tx *Tx) error {
		child, err := tx.AddChild("Anna")
		if err != nil {
			return err
		}

		child.Rules.ResetMinute = 24 * 60
		if err := tx.UpdateChild(child); err == nil {
			t.Error("UpdateChild accepted a reset minute of 1440")
		}

		child.Rules.ResetMinute = 4 * 60
		child.Rules.BudgetMinutes[3] = 90
		if err := tx.UpdateChild(child); err != nil {
			t.Fatalf("UpdateChild with valid rules: %v", err)
		}
		stored, err := tx.ChildByID(child.ID)
		if err != nil {
			return err
		}
		if stored.Rules.ResetMinute != 240 || stored.Rules.BudgetMinutes[3] != 90 {
			t.Errorf("stored rules = %+v, want the valid update", stored.Rules)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestFailedTransactionRollsBack(t *testing.T) {
	s, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := context.Background()

	err = s.InTx(ctx, func(tx *Tx) error {
		if _, err := tx.AddChild("Anna"); err != nil {
			return err
		}
		_, err := tx.AddChild("Anna") // name is unique
		return err
	})
	if err == nil {
		t.Fatal("duplicate child name was accepted")
	}

	err = s.InTx(ctx, func(tx *Tx) error {
		children, err := tx.Children()
		if len(children) != 0 {
			t.Errorf("children after a failed transaction = %+v, want none", children)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}
