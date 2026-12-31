package store

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
)

var laptopInfo = SystemInfo{
	Hostname: "kid-laptop", OSName: "Gentoo Linux", Kernel: "6.18.63", Architecture: "amd64",
	CPUModel: "AMD Ryzen 5", CPUCores: 12, MemoryBytes: 16 << 30, BootTime: 1767000000, ClientVersion: "v1.2.3",
}

func TestRecordPollStoresTheInfoAndWhenItPolled(t *testing.T) {
	s := openMemory(t)
	poll1, poll2 := time.Unix(1767100000, 0), time.Unix(1767100030, 0)
	err := s.InTx(context.Background(), func(tx *Tx) error {
		computer, _, err := tx.AddComputer("laptop")
		if err != nil {
			return err
		}
		if computer.System.Reported() || !computer.LastPoll.IsZero() {
			t.Errorf("new computer has %+v, polled %v; want nothing", computer.System, computer.LastPoll)
		}
		if err := tx.RecordPoll(computer, &laptopInfo, poll1); err != nil {
			return err
		}
		got, err := tx.ComputerByID(computer.ID)
		if err != nil {
			return err
		}
		if diff := cmp.Diff(Computer{ID: computer.ID, Name: "laptop", System: laptopInfo, LastPoll: poll1}, got); diff != "" {
			t.Errorf("computer after the first poll differs (-want +got):\n%s", diff)
		}

		// An older client sends nothing: the stored info stays, the time moves on.
		if err := tx.RecordPoll(got, nil, poll2); err != nil {
			return err
		}
		got, err = tx.ComputerByID(computer.ID)
		if err != nil {
			return err
		}
		if got.System != laptopInfo || !got.LastPoll.Equal(poll2) {
			t.Errorf("after a poll without info: %+v, polled %v; want the same info, polled %v", got.System, got.LastPoll, poll2)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestRecordPollWritesTheInfoOnlyWhenItChanged(t *testing.T) {
	s := openMemory(t)
	for _, statement := range []string{
		"CREATE TABLE info_writes (n INTEGER)",
		"CREATE TRIGGER count_info_writes AFTER UPDATE OF hostname ON computers BEGIN INSERT INTO info_writes VALUES (1); END",
	} {
		if _, err := s.db.Exec(statement); err != nil {
			t.Fatal(err)
		}
	}
	rebooted := laptopInfo
	rebooted.BootTime++
	err := s.InTx(context.Background(), func(tx *Tx) error {
		computer, _, err := tx.AddComputer("laptop")
		if err != nil {
			return err
		}
		for _, info := range []SystemInfo{laptopInfo, laptopInfo, rebooted} {
			computer, err = tx.ComputerByID(computer.ID)
			if err != nil {
				return err
			}
			if err := tx.RecordPoll(computer, &info, time.Unix(1767100000, 0)); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	var writes int
	if err := s.db.QueryRow("SELECT count(*) FROM info_writes").Scan(&writes); err != nil {
		t.Fatal(err)
	}
	if writes != 2 {
		t.Errorf("the info was written %d times for 3 polls with 2 different infos, want 2", writes)
	}
}

func TestComputersListTheirInfo(t *testing.T) {
	s := openMemory(t)
	err := s.InTx(context.Background(), func(tx *Tx) error {
		desk, _, err := tx.AddComputer("desk")
		if err != nil {
			return err
		}
		if _, _, err := tx.AddComputer("attic"); err != nil {
			return err
		}
		if err := tx.RecordPoll(desk, &laptopInfo, time.Unix(1767100000, 0)); err != nil {
			return err
		}
		computers, err := tx.Computers()
		if err != nil {
			return err
		}
		if len(computers) != 2 || computers[0].Name != "attic" || computers[0].System.Reported() || computers[1].System != laptopInfo {
			t.Errorf("computers = %+v, want attic without info, then desk with it", computers)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestComputerByIDReportsNotFound(t *testing.T) {
	s := openMemory(t)
	err := s.InTx(context.Background(), func(tx *Tx) error {
		_, err := tx.ComputerByID(7)
		return err
	})
	if err != ErrNotFound {
		t.Errorf("error = %v, want ErrNotFound", err)
	}
}

func TestComputersOfAnOlderDatabaseHaveNoInfo(t *testing.T) {
	path := filepath.Join(t.TempDir(), "screentime.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	// Back to the schema before the system information, with a computer in it.
	for _, statement := range []string{
		"ALTER TABLE computers DROP COLUMN hostname", "ALTER TABLE computers DROP COLUMN os_name",
		"ALTER TABLE computers DROP COLUMN kernel", "ALTER TABLE computers DROP COLUMN architecture",
		"ALTER TABLE computers DROP COLUMN cpu_model", "ALTER TABLE computers DROP COLUMN cpu_cores",
		"ALTER TABLE computers DROP COLUMN memory_bytes", "ALTER TABLE computers DROP COLUMN boot_time",
		"ALTER TABLE computers DROP COLUMN client_version", "ALTER TABLE computers DROP COLUMN last_poll",
		"PRAGMA user_version = 10",
		"INSERT INTO computers (name, token_hash) VALUES ('old', x'01')",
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
		computers, err := tx.Computers()
		if err != nil {
			return err
		}
		if diff := cmp.Diff([]Computer{{ID: 1, Name: "old"}}, computers); diff != "" {
			t.Errorf("computers differ (-want +got):\n%s", diff)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func openMemory(t *testing.T) *Store {
	t.Helper()
	s, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}
