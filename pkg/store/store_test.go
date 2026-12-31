package store

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	screentimev1 "github.com/gentoomaniac/screentime/pkg/api/screentime/v1"
	"github.com/gentoomaniac/screentime/pkg/rules"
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

	want := []string{"children", "commands", "computer_events", "computers", "extra_minutes", "grant_history", "grants", "hour_usage", "logins", "push_subscriptions", "requests", "settings", "usage"}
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

func TestPasswordHashIsEmptyUntilSetAndReplaced(t *testing.T) {
	s, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	err = s.InTx(context.Background(), func(tx *Tx) error {
		for _, step := range []struct{ set, want string }{{"", ""}, {"first", "first"}, {"second", "second"}} {
			if step.set != "" {
				if err := tx.SetPasswordHash(step.set); err != nil {
					return err
				}
			}
			if got, err := tx.PasswordHash(); err != nil || got != step.want {
				t.Errorf("PasswordHash after setting %q = %q, %v; want %q", step.set, got, err, step.want)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestChildByIDReportsNotFound(t *testing.T) {
	s, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	err = s.InTx(context.Background(), func(tx *Tx) error {
		if _, err := tx.ChildByID(42); !errors.Is(err, ErrNotFound) {
			t.Errorf("ChildByID(42) error = %v, want ErrNotFound", err)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestGrantIsReplacedEndedAndIgnoredOnceExpired(t *testing.T) {
	s, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	now := time.Unix(1_800_000_000, 0)
	hour := rules.Grant{Until: now.Add(time.Hour), Counts: true}
	quarter := rules.Grant{Until: now.Add(15 * time.Minute)}

	err = s.InTx(context.Background(), func(tx *Tx) error {
		anna, err := tx.AddChild("Anna")
		if err != nil {
			return err
		}
		ben, err := tx.AddChild("Ben")
		if err != nil {
			return err
		}
		steps := []struct {
			name string
			do   func() error
			at   time.Time
			want rules.Grant
		}{
			{"none yet", func() error { return nil }, now, rules.Grant{}},
			{"set", func() error { return tx.SetGrant(anna.ID, hour, now, "") }, now, hour},
			{"replaced", func() error { return tx.SetGrant(anna.ID, quarter, now, "") }, now, quarter},
			{"expired at its end", func() error { return nil }, quarter.Until, rules.Grant{}},
			{"set again", func() error { return tx.SetGrant(anna.ID, hour, now, "") }, now, hour},
			{"ended", func() error { return tx.EndGrant(anna.ID, now) }, now, rules.Grant{}},
			{"ending none is fine", func() error { return tx.EndGrant(anna.ID, now) }, now, rules.Grant{}},
		}
		for _, step := range steps {
			if err := step.do(); err != nil {
				return fmt.Errorf("%s: %w", step.name, err)
			}
			got, err := tx.ActiveGrant(anna.ID, step.at)
			if err != nil {
				return err
			}
			if !got.Until.Equal(step.want.Until) || got.Counts != step.want.Counts {
				t.Errorf("%s: grant = %+v, want %+v", step.name, got, step.want)
			}
		}

		if err := tx.SetGrant(anna.ID, hour, now, ""); err != nil {
			return err
		}
		other, err := tx.ActiveGrant(ben.ID, now)
		if err != nil || other != (rules.Grant{}) {
			t.Errorf("another child's grant = %+v, %v; want none", other, err)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestUnlinkLoginAndRemoveComputerDeleteTheirRows(t *testing.T) {
	s, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	err = s.InTx(context.Background(), func(tx *Tx) error {
		anna, err := tx.AddChild("Anna")
		if err != nil {
			return err
		}
		desk, _, err := tx.AddComputer("desk")
		if err != nil {
			return err
		}
		lap, _, err := tx.AddComputer("lap")
		if err != nil {
			return err
		}
		var logins []Login
		for _, computer := range []string{"desk", "desk", "lap"} {
			login, err := tx.LinkLogin("Anna", computer, uint32(1000+len(logins)), nil)
			if err != nil {
				return err
			}
			if err := tx.RecordReport(login.ID, "2026-12-29", 5, 3, false, time.Unix(0, 0)); err != nil {
				return err
			}
			if err := tx.RecordHours(login.ID, "2026-12-29", map[int]int{9: 4}); err != nil {
				return err
			}
			logins = append(logins, login)
		}
		if err := tx.AddCommand(anna.ID, screentimev1.Command_COMMAND_LOCK_NOW); err != nil {
			return err
		}

		if err := tx.UnlinkLogin(logins[0].ID); err != nil {
			return err
		}
		if err := tx.RemoveComputer(desk.ID); err != nil {
			return err
		}

		got, err := tx.Logins()
		if err != nil {
			return err
		}
		if len(got) != 1 || got[0].ID != logins[2].ID {
			t.Errorf("logins = %+v, want only the one on the laptop", got)
		}
		computers, err := tx.Computers()
		if err != nil {
			return err
		}
		if len(computers) != 1 || computers[0].ID != lap.ID {
			t.Errorf("computers = %+v, want only the laptop", computers)
		}
		used, err := tx.UsedMinutes(Login{ChildID: anna.ID}, "2026-12-29")
		if err != nil || used != 5 {
			t.Errorf("used = %d, %v; want 5 from the laptop's login only", used, err)
		}
		overtime, err := tx.OvertimeMinutes(anna.ID, "2026-12-29", "2026-12-29")
		if diff := cmp.Diff(map[string]int{"2026-12-29": 3}, overtime); err != nil || diff != "" {
			t.Errorf("overtime differs (-want +got), %v:\n%s", err, diff)
		}
		for _, gone := range []Login{logins[0], logins[1]} {
			hours, err := tx.HourMinutes(gone.ID, "2026-12-29")
			if err != nil || len(hours) != 0 {
				t.Errorf("hours of login %d = %v, %v; want none", gone.ID, hours, err)
			}
		}
		hours, err := tx.HourMinutes(logins[2].ID, "2026-12-29")
		if diff := cmp.Diff(map[int]int{9: 4}, hours); err != nil || diff != "" {
			t.Errorf("hours of the laptop's login differ (-want +got), %v:\n%s", err, diff)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestLogoutAfterGraceIsOffForExistingChildrenAndStored(t *testing.T) {
	path := filepath.Join(t.TempDir(), "screentime.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	// Take the database back to the schema before the setting (the first three migrations), with a
	// child in it. Columns added since are dropped too, so their migrations can run again: a later
	// migration has to add its undoing to this list, and the version number below stays at 3.
	for _, statement := range []string{
		"DROP TABLE computer_events",
		"ALTER TABLE computers DROP COLUMN applied_mode",
		"ALTER TABLE computers DROP COLUMN armed",
		"ALTER TABLE computers DROP COLUMN last_poll",
		"ALTER TABLE computers DROP COLUMN client_version",
		"ALTER TABLE computers DROP COLUMN boot_time",
		"ALTER TABLE computers DROP COLUMN memory_bytes",
		"ALTER TABLE computers DROP COLUMN cpu_cores",
		"ALTER TABLE computers DROP COLUMN cpu_model",
		"ALTER TABLE computers DROP COLUMN architecture",
		"ALTER TABLE computers DROP COLUMN kernel",
		"ALTER TABLE computers DROP COLUMN os_name",
		"ALTER TABLE computers DROP COLUMN hostname",
		"DROP TABLE grant_history",
		"DROP TABLE hour_usage",
		"DROP TABLE push_subscriptions",
		"DROP TABLE requests",
		"ALTER TABLE usage DROP COLUMN overtime_minutes",
		"ALTER TABLE children DROP COLUMN statistics",
		"ALTER TABLE children DROP COLUMN logout_after_grace",
		"PRAGMA user_version = 3",
		`INSERT INTO children (name, reset_minute, budget_minutes, allowed, denied, warning_minutes, grace_minutes)
		 VALUES ('Old', 0, '[120,120,120,120,120,120,120]', '[[],[],[],[],[],[],[]]', '[[],[],[],[],[],[],[]]', '[10]', 10)`,
	} {
		if _, err := s.db.Exec(statement); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}

	s, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	err = s.InTx(context.Background(), func(tx *Tx) error {
		child, err := tx.ChildByID(1)
		if err != nil {
			return err
		}
		if child.LogoutAfterGrace {
			t.Error("LogoutAfterGrace of an existing child = true, want false")
		}
		if !child.Statistics {
			t.Error("Statistics of an existing child = false, want on")
		}
		child.LogoutAfterGrace = true
		if err := tx.UpdateChild(child); err != nil {
			return err
		}
		stored, err := tx.ChildByID(1)
		if err != nil {
			return err
		}
		if !stored.LogoutAfterGrace {
			t.Error("LogoutAfterGrace after UpdateChild(true) = false, want true")
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestOvertimeIsSummedPerBudgetDayAndNeverLowered(t *testing.T) {
	s, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	err = s.InTx(context.Background(), func(tx *Tx) error {
		anna, err := tx.AddChild("Anna")
		if err != nil {
			return err
		}
		ben, err := tx.AddChild("Ben")
		if err != nil {
			return err
		}
		if _, _, err := tx.AddComputer("desk"); err != nil {
			return err
		}
		login := func(child string, uid uint32) Login {
			l, err := tx.LinkLogin(child, "desk", uid, nil)
			if err != nil {
				t.Fatal(err)
			}
			return l
		}
		annaFirst, annaSecond, benOnly := login("Anna", 1000), login("Anna", 1001), login("Ben", 1002)
		for _, r := range []struct {
			login            Login
			day              string
			minutes, overdue int
		}{
			{annaFirst, "2026-12-27", 50, 9},
			{annaFirst, "2026-12-28", 50, 0},
			{annaFirst, "2026-12-29", 50, 4},
			{annaFirst, "2026-12-29", 60, 2}, // a lower overtime report changes nothing
			{annaSecond, "2026-12-29", 10, 5},
			{benOnly, "2026-12-29", 10, 7},
			{annaFirst, "2027-01-05", 10, 11}, // from a clock in the future
		} {
			if err := tx.RecordReport(r.login.ID, r.day, r.minutes, r.overdue, false, time.Unix(0, 0)); err != nil {
				return err
			}
		}

		got, err := tx.OvertimeMinutes(anna.ID, "2026-12-28", "2026-12-30")
		if err != nil {
			return err
		}
		// 2026-12-27 is before the first day asked for, 2026-12-28 had none, 2027-01-05 is after the last.
		if diff := cmp.Diff(map[string]int{"2026-12-29": 9}, got); diff != "" {
			t.Errorf("Anna's overtime differs (-want +got):\n%s", diff)
		}
		got, err = tx.OvertimeMinutes(ben.ID, "2026-12-01", "2026-12-31")
		if err != nil {
			return err
		}
		if diff := cmp.Diff(map[string]int{"2026-12-29": 7}, got); diff != "" {
			t.Errorf("Ben's overtime differs (-want +got):\n%s", diff)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestHourMinutesNeverLowered(t *testing.T) {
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
		login, err := tx.LinkLogin("Anna", "desk", 1000, nil)
		if err != nil {
			return err
		}
		for _, report := range []map[int]int{{8: 30, 9: 10}, {8: 20, 9: 15, 23: 1}} {
			if err := tx.RecordHours(login.ID, "2026-12-29", report); err != nil {
				return err
			}
		}

		got, err := tx.HourMinutes(login.ID, "2026-12-29")
		if err != nil {
			return err
		}
		if diff := cmp.Diff(map[int]int{8: 30, 9: 15, 23: 1}, got); diff != "" {
			t.Errorf("hours differ (-want +got):\n%s", diff)
		}
		if err := tx.RecordHours(login.ID, "2026-12-29", map[int]int{24: 1}); err == nil {
			t.Error("hour 24 was stored")
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestGrantHistoryKeepsEveryGrantAndWhenItEndedEarly(t *testing.T) {
	s, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	at := func(minutes int) time.Time {
		return time.Unix(1_800_000_000, 0).Add(time.Duration(minutes) * time.Minute)
	}
	err = s.InTx(context.Background(), func(tx *Tx) error {
		anna, err := tx.AddChild("Anna")
		if err != nil {
			return err
		}
		ben, err := tx.AddChild("Ben")
		if err != nil {
			return err
		}
		for _, step := range []func() error{
			func() error { return tx.SetGrant(anna.ID, rules.Grant{Until: at(60), Counts: true}, at(0), "") },
			// Replaces the first at minute 10, which ends it then.
			func() error { return tx.SetGrant(anna.ID, rules.Grant{Until: at(40)}, at(10), "r1") },
			func() error { return tx.EndGrant(anna.ID, at(20)) },
			// Ending when none runs changes nothing, and a grant that ran out is not "ended".
			func() error { return tx.EndGrant(anna.ID, at(25)) },
			func() error { return tx.SetGrant(anna.ID, rules.Grant{Until: at(50)}, at(30), "") },
			func() error { return tx.EndGrant(anna.ID, at(55)) },
			func() error { return tx.SetGrant(ben.ID, rules.Grant{Until: at(90)}, at(60), "") },
		} {
			if err := step(); err != nil {
				return err
			}
		}

		got, err := tx.GrantHistory(anna.ID)
		if err != nil {
			return err
		}
		want := []GrantRecord{
			{From: at(0), Until: at(60), Counts: true, Ended: at(10)},
			{From: at(10), Until: at(40), RequestID: "r1", Ended: at(20)},
			{From: at(30), Until: at(50)},
		}
		if diff := cmp.Diff(want, got); diff != "" {
			t.Errorf("Anna's history differs (-want +got):\n%s", diff)
		}
		got, err = tx.GrantHistory(ben.ID)
		if err != nil {
			return err
		}
		if diff := cmp.Diff([]GrantRecord{{From: at(60), Until: at(90)}}, got); diff != "" {
			t.Errorf("Ben's history differs (-want +got):\n%s", diff)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
