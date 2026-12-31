package store

import (
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	screentimev1 "github.com/gentoomaniac/screentime/pkg/api/screentime/v1"
	"github.com/gentoomaniac/screentime/pkg/rules"
)

// Defaults for a new child.
const (
	defaultBudgetMinutes = 120
	defaultGraceMinutes  = 10
)

var defaultWarningMinutes = []int{10, 2}

// Child is a person with limits. Rules are the shared rule set; a login with an own budget
// replaces only the budget.
type Child struct {
	ID             int64
	Name           string
	Rules          rules.RuleSet
	WarningMinutes []int
	GraceMinutes   int
	// LogoutAfterGrace ends desktop sessions once the grace period is over; if not, they are
	// only locked. Text and SSH sessions are always logged out.
	LogoutAfterGrace bool
	// Statistics is whether history is kept for the graphs. Off keeps only what enforcement
	// needs, and no hourly use.
	Statistics bool
}

// Computer is a machine running the client.
type Computer struct {
	ID   int64
	Name string
	// System is what the client reported about the machine, empty until it does.
	System SystemInfo
	// LastPoll is when the client last polled; zero until the first poll.
	LastPoll time.Time
	// Armed is what the parents chose: the client enforces. Otherwise it is in test mode and only
	// records what it would do.
	Armed bool
	// Applied is the mode the client said it applies in its last poll.
	Applied AppliedMode
}

// AppliedMode is the mode a client reports it is in.
type AppliedMode string

const (
	// AppliedUnknown is a client that does not say: one older than test mode, which always
	// enforces, or none has polled yet.
	AppliedUnknown AppliedMode = ""
	AppliedTest    AppliedMode = "test"
	AppliedArmed   AppliedMode = "armed"
)

// SystemInfo is what a computer's client says about the machine. The store keeps it as given:
// limiting what a client may send is up to the caller.
type SystemInfo struct {
	Hostname, OSName, Kernel, Architecture, CPUModel string
	CPUCores                                         int
	MemoryBytes                                      int64
	// BootTime is in unix seconds, 0 if unknown.
	BootTime      int64
	ClientVersion string
}

// Reported is whether a client has sent system information: every such client sends its version,
// so an empty one means none has (an older client, or no poll yet).
func (s SystemInfo) Reported() bool { return s.ClientVersion != "" }

// Login is a child's account (uid) on a computer.
type Login struct {
	ID         int64
	ChildID    int64
	ComputerID int64
	UID        uint32
	// OwnBudget is per weekday; nil means the login counts toward the child's shared budget.
	OwnBudget []int
	IsAdmin   bool
	// LastSeen is zero until the computer first reports the login.
	LastSeen time.Time
}

// NewToken makes a computer token: 32 random bytes in base64url form. Only its hash is stored.
func NewToken() (string, error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(raw), nil
}

func hashToken(token string) []byte {
	sum := sha256.Sum256([]byte(token))
	return sum[:]
}

func toJSON(v any) string {
	encoded, err := json.Marshal(v)
	if err != nil {
		panic(fmt.Sprintf("encode %T: %v", v, err)) // only plain slices and structs go in
	}
	return string(encoded)
}

// AddChild adds a child with 120 minutes every day, a reset at 00:00 and no windows.
func (tx *Tx) AddChild(name string) (Child, error) {
	const days = 7
	child := Child{
		Name: name,
		Rules: rules.RuleSet{
			BudgetMinutes: make([]int, days),
			Allowed:       make([][]rules.Window, days),
			Denied:        make([][]rules.Window, days),
		},
		WarningMinutes: defaultWarningMinutes,
		GraceMinutes:   defaultGraceMinutes,
		Statistics:     true,
	}
	for day := range child.Rules.BudgetMinutes {
		child.Rules.BudgetMinutes[day] = defaultBudgetMinutes
	}
	result, err := tx.tx.ExecContext(tx.ctx, `
		INSERT INTO children (name, reset_minute, budget_minutes, allowed, denied, warning_minutes, grace_minutes)
		VALUES (?, ?, ?, ?, ?, ?, ?)`,
		name, child.Rules.ResetMinute, toJSON(child.Rules.BudgetMinutes), toJSON(child.Rules.Allowed),
		toJSON(child.Rules.Denied), toJSON(child.WarningMinutes), child.GraceMinutes)
	if err != nil {
		return Child{}, fmt.Errorf("add child %q: %w", name, err)
	}
	child.ID, err = result.LastInsertId()
	return child, err
}

// UpdateChild stores the child's rules, warning and grace minutes and the logout setting.
func (tx *Tx) UpdateChild(child Child) error {
	if err := child.Rules.Validate(); err != nil {
		return fmt.Errorf("rules of child %q: %w", child.Name, err)
	}
	_, err := tx.tx.ExecContext(tx.ctx, `
		UPDATE children
		SET reset_minute = ?, budget_minutes = ?, allowed = ?, denied = ?, warning_minutes = ?, grace_minutes = ?, logout_after_grace = ?
		WHERE id = ?`,
		child.Rules.ResetMinute, toJSON(child.Rules.BudgetMinutes), toJSON(child.Rules.Allowed),
		toJSON(child.Rules.Denied), toJSON(child.WarningMinutes), child.GraceMinutes, child.LogoutAfterGrace, child.ID)
	return err
}

// SetStatistics turns the child's statistics on or off. It deletes nothing; see PruneHistory and
// DeleteHourUsage.
func (tx *Tx) SetStatistics(childID int64, on bool) error {
	_, err := tx.tx.ExecContext(tx.ctx, "UPDATE children SET statistics = ? WHERE id = ?", on, childID)
	return err
}

// AddComputer adds a computer and returns it with its token, which is not stored and cannot be
// shown again.
func (tx *Tx) AddComputer(name string) (Computer, string, error) {
	token, err := NewToken()
	if err != nil {
		return Computer{}, "", err
	}
	// A computer added now starts in test mode; only those from before it stay armed.
	result, err := tx.tx.ExecContext(tx.ctx,
		"INSERT INTO computers (name, token_hash, armed) VALUES (?, ?, 0)", name, hashToken(token))
	if err != nil {
		return Computer{}, "", fmt.Errorf("add computer %q: %w", name, err)
	}
	id, err := result.LastInsertId()
	return Computer{ID: id, Name: name}, token, err
}

const computerColumns = `id, name, hostname, os_name, kernel, architecture, cpu_model, cpu_cores,
	memory_bytes, boot_time, client_version, last_poll, armed, applied_mode`

func scanComputer(row interface{ Scan(...any) error }) (Computer, error) {
	var c Computer
	var lastPoll sql.NullInt64
	err := row.Scan(&c.ID, &c.Name, &c.System.Hostname, &c.System.OSName, &c.System.Kernel, &c.System.Architecture,
		&c.System.CPUModel, &c.System.CPUCores, &c.System.MemoryBytes, &c.System.BootTime, &c.System.ClientVersion, &lastPoll, &c.Armed, &c.Applied)
	if lastPoll.Valid {
		c.LastPoll = time.Unix(lastPoll.Int64, 0)
	}
	return c, err
}

// ComputerByToken finds the computer a token belongs to, or ErrNotFound.
func (tx *Tx) ComputerByToken(token string) (Computer, error) {
	computer, err := scanComputer(tx.tx.QueryRowContext(tx.ctx,
		"SELECT "+computerColumns+" FROM computers WHERE token_hash = ?", hashToken(token)))
	if errors.Is(err, sql.ErrNoRows) {
		return Computer{}, ErrNotFound
	}
	return computer, err
}

// ComputerByID returns the computer with that id, or ErrNotFound.
func (tx *Tx) ComputerByID(id int64) (Computer, error) {
	computer, err := scanComputer(tx.tx.QueryRowContext(tx.ctx,
		"SELECT "+computerColumns+" FROM computers WHERE id = ?", id))
	if errors.Is(err, sql.ErrNoRows) {
		return Computer{}, ErrNotFound
	}
	return computer, err
}

// RecordPoll notes that the computer polled and in which mode it said it is, and stores the system
// information it sent if that differs from what computer (as read before the poll) holds. A nil
// info, from a client that sends none, leaves the stored one alone.
func (tx *Tx) RecordPoll(computer Computer, info *SystemInfo, applied AppliedMode, now time.Time) error {
	if _, err := tx.tx.ExecContext(tx.ctx, "UPDATE computers SET last_poll = ?, applied_mode = ? WHERE id = ?", now.Unix(), applied, computer.ID); err != nil {
		return err
	}
	if info == nil || *info == computer.System {
		return nil
	}
	_, err := tx.tx.ExecContext(tx.ctx, `
		UPDATE computers SET hostname = ?, os_name = ?, kernel = ?, architecture = ?, cpu_model = ?,
			cpu_cores = ?, memory_bytes = ?, boot_time = ?, client_version = ?
		WHERE id = ?`,
		info.Hostname, info.OSName, info.Kernel, info.Architecture, info.CPUModel,
		info.CPUCores, info.MemoryBytes, info.BootTime, info.ClientVersion, computer.ID)
	return err
}

// LinkLogin links a uid on a computer to a child, by names. A nil ownBudget means the login
// counts toward the child's shared budget.
func (tx *Tx) LinkLogin(childName, computerName string, uid uint32, ownBudget []int) (Login, error) {
	login := Login{UID: uid, OwnBudget: ownBudget}
	if ownBudget != nil && len(ownBudget) != 7 {
		return Login{}, fmt.Errorf("own budget has %d weekdays, want 7", len(ownBudget))
	}
	if slices.ContainsFunc(ownBudget, func(minutes int) bool { return minutes < 0 }) {
		return Login{}, fmt.Errorf("own budget %v has a negative value", ownBudget)
	}
	err := tx.tx.QueryRowContext(tx.ctx, "SELECT id FROM children WHERE name = ?", childName).Scan(&login.ChildID)
	if errors.Is(err, sql.ErrNoRows) {
		return Login{}, fmt.Errorf("child %q: %w", childName, ErrNotFound)
	} else if err != nil {
		return Login{}, err
	}
	err = tx.tx.QueryRowContext(tx.ctx, "SELECT id FROM computers WHERE name = ?", computerName).Scan(&login.ComputerID)
	if errors.Is(err, sql.ErrNoRows) {
		return Login{}, fmt.Errorf("computer %q: %w", computerName, ErrNotFound)
	} else if err != nil {
		return Login{}, err
	}
	var own any
	if ownBudget != nil {
		own = toJSON(ownBudget)
	}
	result, err := tx.tx.ExecContext(tx.ctx,
		"INSERT INTO logins (child_id, computer_id, uid, own_budget) VALUES (?, ?, ?, ?)",
		login.ChildID, login.ComputerID, uid, own)
	if err != nil {
		return Login{}, fmt.Errorf("link uid %d on %q to %q: %w", uid, computerName, childName, err)
	}
	login.ID, err = result.LastInsertId()
	return login, err
}

// Children lists all children by name.
func (tx *Tx) Children() ([]Child, error) {
	rows, err := tx.tx.QueryContext(tx.ctx, `
		SELECT id, name, reset_minute, budget_minutes, allowed, denied, warning_minutes, grace_minutes, logout_after_grace, statistics
		FROM children ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var children []Child
	for rows.Next() {
		child, err := scanChild(rows)
		if err != nil {
			return nil, err
		}
		children = append(children, child)
	}
	return children, rows.Err()
}

func scanChild(row interface{ Scan(...any) error }) (Child, error) {
	var child Child
	var budget, allowed, denied, warning string
	err := row.Scan(&child.ID, &child.Name, &child.Rules.ResetMinute, &budget, &allowed, &denied, &warning,
		&child.GraceMinutes, &child.LogoutAfterGrace, &child.Statistics)
	if err != nil {
		return Child{}, err
	}
	for _, field := range []struct {
		name string
		from string
		to   any
	}{
		{"budget_minutes", budget, &child.Rules.BudgetMinutes},
		{"allowed", allowed, &child.Rules.Allowed},
		{"denied", denied, &child.Rules.Denied},
		{"warning_minutes", warning, &child.WarningMinutes},
	} {
		if err := json.Unmarshal([]byte(field.from), field.to); err != nil {
			return Child{}, fmt.Errorf("child %q: decode %s: %w", child.Name, field.name, err)
		}
	}
	return child, nil
}

// Computers lists all computers by name.
func (tx *Tx) Computers() ([]Computer, error) {
	rows, err := tx.tx.QueryContext(tx.ctx, "SELECT "+computerColumns+" FROM computers ORDER BY name")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var computers []Computer
	for rows.Next() {
		computer, err := scanComputer(rows)
		if err != nil {
			return nil, err
		}
		computers = append(computers, computer)
	}
	return computers, rows.Err()
}

// Logins lists all logins, ordered by computer, then uid.
func (tx *Tx) Logins() ([]Login, error) {
	return tx.queryLogins("SELECT id, child_id, computer_id, uid, own_budget, is_admin, last_seen FROM logins ORDER BY computer_id, uid")
}

// LoginsOfComputer lists the logins linked on one computer, with their children by id.
func (tx *Tx) LoginsOfComputer(computerID int64) ([]Login, error) {
	return tx.queryLogins(
		"SELECT id, child_id, computer_id, uid, own_budget, is_admin, last_seen FROM logins WHERE computer_id = ? ORDER BY uid",
		computerID)
}

func (tx *Tx) queryLogins(query string, args ...any) ([]Login, error) {
	rows, err := tx.tx.QueryContext(tx.ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var logins []Login
	for rows.Next() {
		var login Login
		var own sql.NullString
		var lastSeen sql.NullInt64
		if err := rows.Scan(&login.ID, &login.ChildID, &login.ComputerID, &login.UID, &own, &login.IsAdmin, &lastSeen); err != nil {
			return nil, err
		}
		if own.Valid {
			if err := json.Unmarshal([]byte(own.String), &login.OwnBudget); err != nil {
				return nil, fmt.Errorf("login %d: decode own_budget: %w", login.ID, err)
			}
		}
		if lastSeen.Valid {
			login.LastSeen = time.Unix(lastSeen.Int64, 0)
		}
		logins = append(logins, login)
	}
	return logins, rows.Err()
}

// ChildByID returns the child with that id, or ErrNotFound.
func (tx *Tx) ChildByID(id int64) (Child, error) {
	child, err := scanChild(tx.tx.QueryRowContext(tx.ctx, `
		SELECT id, name, reset_minute, budget_minutes, allowed, denied, warning_minutes, grace_minutes, logout_after_grace, statistics
		FROM children WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return Child{}, ErrNotFound
	}
	return child, err
}

// RecordReport stores a login's report: the totals for the budget day, of the minutes used and of
// those of them used while not allowed (each keeping the larger of the old and new value, so a
// late or repeated report changes nothing), the admin flag and when it was seen.
func (tx *Tx) RecordReport(loginID int64, budgetDay string, minutes, overtimeMinutes int, isAdmin bool, now time.Time) error {
	_, err := tx.tx.ExecContext(tx.ctx, `
		INSERT INTO usage (login_id, budget_day, minutes, overtime_minutes) VALUES (?, ?, ?, ?)
		ON CONFLICT (login_id, budget_day) DO UPDATE SET
			minutes = max(minutes, excluded.minutes),
			overtime_minutes = max(overtime_minutes, excluded.overtime_minutes)`,
		loginID, budgetDay, minutes, overtimeMinutes)
	if err != nil {
		return err
	}
	_, err = tx.tx.ExecContext(tx.ctx, "UPDATE logins SET is_admin = ?, last_seen = ? WHERE id = ?",
		isAdmin, now.Unix(), loginID)
	return err
}

// RecordHours stores a login's minutes per hour (0 to 23) of a budget day, keeping the larger of
// the old and new value of each hour, like RecordReport.
func (tx *Tx) RecordHours(loginID int64, budgetDay string, minutes map[int]int) error {
	for hour, hourMinutes := range minutes {
		_, err := tx.tx.ExecContext(tx.ctx, `
			INSERT INTO hour_usage (login_id, budget_day, hour, minutes) VALUES (?, ?, ?, ?)
			ON CONFLICT (login_id, budget_day, hour) DO UPDATE SET minutes = max(minutes, excluded.minutes)`,
			loginID, budgetDay, hour, hourMinutes)
		if err != nil {
			return err
		}
	}
	return nil
}

// DeleteHourUsage deletes the hourly use of all the child's logins.
func (tx *Tx) DeleteHourUsage(childID int64) error {
	_, err := tx.tx.ExecContext(tx.ctx,
		"DELETE FROM hour_usage WHERE login_id IN (SELECT id FROM logins WHERE child_id = ?)", childID)
	return err
}

// HourMinutes returns a login's stored minutes per hour of a budget day; hours without are absent.
func (tx *Tx) HourMinutes(loginID int64, budgetDay string) (map[int]int, error) {
	rows, err := tx.tx.QueryContext(tx.ctx,
		"SELECT hour, minutes FROM hour_usage WHERE login_id = ? AND budget_day = ?", loginID, budgetDay)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	minutes := map[int]int{}
	for rows.Next() {
		var hour, hourMinutes int
		if err := rows.Scan(&hour, &hourMinutes); err != nil {
			return nil, err
		}
		minutes[hour] = hourMinutes
	}
	return minutes, rows.Err()
}

// UsedMinutes is what a login's budget has used on a budget day: for a login with an own budget
// its own total, otherwise the sum over all the child's logins on the shared budget.
func (tx *Tx) UsedMinutes(login Login, budgetDay string) (int, error) {
	var used int
	var err error
	if login.OwnBudget != nil {
		err = tx.tx.QueryRowContext(tx.ctx,
			"SELECT COALESCE(SUM(minutes), 0) FROM usage WHERE login_id = ? AND budget_day = ?",
			login.ID, budgetDay).Scan(&used)
	} else {
		err = tx.tx.QueryRowContext(tx.ctx, `
			SELECT COALESCE(SUM(u.minutes), 0) FROM usage u JOIN logins l ON l.id = u.login_id
			WHERE l.child_id = ? AND l.own_budget IS NULL AND u.budget_day = ?`,
			login.ChildID, budgetDay).Scan(&used)
	}
	return used, err
}

// OvertimeMinutes is what all the child's logins used while not allowed, per budget day from
// firstBudgetDay to lastBudgetDay, both included; days without any are absent. The last day keeps
// out what a client with a clock in the future reported.
func (tx *Tx) OvertimeMinutes(childID int64, firstBudgetDay, lastBudgetDay string) (map[string]int, error) {
	rows, err := tx.tx.QueryContext(tx.ctx, `
		SELECT u.budget_day, SUM(u.overtime_minutes) FROM usage u JOIN logins l ON l.id = u.login_id
		WHERE l.child_id = ? AND u.budget_day BETWEEN ? AND ?
		GROUP BY u.budget_day HAVING SUM(u.overtime_minutes) > 0`,
		childID, firstBudgetDay, lastBudgetDay)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	overtime := map[string]int{}
	for rows.Next() {
		var day string
		var minutes int
		if err := rows.Scan(&day, &minutes); err != nil {
			return nil, err
		}
		overtime[day] = minutes
	}
	return overtime, rows.Err()
}

// AddExtraMinutes tops up the child's shared budget for one budget day.
func (tx *Tx) AddExtraMinutes(childID int64, budgetDay string, minutes int) error {
	_, err := tx.tx.ExecContext(tx.ctx, `
		INSERT INTO extra_minutes (child_id, budget_day, minutes) VALUES (?, ?, ?)
		ON CONFLICT (child_id, budget_day) DO UPDATE SET minutes = minutes + excluded.minutes`,
		childID, budgetDay, minutes)
	return err
}

// ExtraMinutes is the top-up added to the child's shared budget for a budget day.
func (tx *Tx) ExtraMinutes(childID int64, budgetDay string) (int, error) {
	var extra int
	err := tx.tx.QueryRowContext(tx.ctx,
		"SELECT COALESCE(SUM(minutes), 0) FROM extra_minutes WHERE child_id = ? AND budget_day = ?",
		childID, budgetDay).Scan(&extra)
	return extra, err
}

// GrantRecord is one grant in the child's history. The grants table only holds the current one,
// which enforcement reads; the history is for the statistics.
type GrantRecord struct {
	From, Until time.Time
	Counts      bool
	// RequestID is the request the grant approved; empty if the parent made it on their own.
	RequestID string
	// Ended is when the grant was ended or replaced before Until; zero if it ran its course.
	Ended time.Time
}

// SetGrant gives the child a grant at now, replacing the one it had, and adds it to the history.
// requestID is the request it approves, if any.
func (tx *Tx) SetGrant(childID int64, grant rules.Grant, now time.Time, requestID string) error {
	if err := tx.endGrantRecords(childID, now); err != nil {
		return err
	}
	_, err := tx.tx.ExecContext(tx.ctx, `
		INSERT INTO grant_history (child_id, from_at, until, counts, request_id) VALUES (?, ?, ?, ?, ?)`,
		childID, now.Unix(), grant.Until.Unix(), grant.Counts, requestID)
	if err != nil {
		return err
	}
	_, err = tx.tx.ExecContext(tx.ctx, `
		INSERT INTO grants (child_id, until, counts) VALUES (?, ?, ?)
		ON CONFLICT (child_id) DO UPDATE SET until = excluded.until, counts = excluded.counts`,
		childID, grant.Until.Unix(), grant.Counts)
	return err
}

// EndGrant removes the child's grant, if any, and records in the history that it ended at now.
func (tx *Tx) EndGrant(childID int64, now time.Time) error {
	if err := tx.endGrantRecords(childID, now); err != nil {
		return err
	}
	_, err := tx.tx.ExecContext(tx.ctx, "DELETE FROM grants WHERE child_id = ?", childID)
	return err
}

// endGrantRecords marks the child's grants that are still running at now as ended then.
func (tx *Tx) endGrantRecords(childID int64, now time.Time) error {
	_, err := tx.tx.ExecContext(tx.ctx,
		"UPDATE grant_history SET ended = ? WHERE child_id = ? AND ended IS NULL AND until > ?",
		now.Unix(), childID, now.Unix())
	return err
}

// GrantHistory lists the child's grants, oldest first.
func (tx *Tx) GrantHistory(childID int64) ([]GrantRecord, error) {
	rows, err := tx.tx.QueryContext(tx.ctx, `
		SELECT from_at, until, counts, request_id, ended FROM grant_history
		WHERE child_id = ? ORDER BY from_at, id`, childID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var history []GrantRecord
	for rows.Next() {
		var record GrantRecord
		var from, until int64
		var ended sql.NullInt64
		if err := rows.Scan(&from, &until, &record.Counts, &record.RequestID, &ended); err != nil {
			return nil, err
		}
		record.From, record.Until = time.Unix(from, 0), time.Unix(until, 0)
		if ended.Valid {
			record.Ended = time.Unix(ended.Int64, 0)
		}
		history = append(history, record)
	}
	return history, rows.Err()
}

// ActiveGrant is the child's grant if it has not ended at now, else the zero Grant.
func (tx *Tx) ActiveGrant(childID int64, now time.Time) (rules.Grant, error) {
	var until int64
	var counts bool
	err := tx.tx.QueryRowContext(tx.ctx,
		"SELECT until, counts FROM grants WHERE child_id = ? AND until > ?", childID, now.Unix()).
		Scan(&until, &counts)
	if errors.Is(err, sql.ErrNoRows) {
		return rules.Grant{}, nil
	}
	return rules.Grant{Until: time.Unix(until, 0), Counts: counts}, err
}

// AddCommand queues a command for every login of the child.
func (tx *Tx) AddCommand(childID int64, command screentimev1.Command) error {
	_, err := tx.tx.ExecContext(tx.ctx,
		"INSERT INTO commands (login_id, command) SELECT id, ? FROM logins WHERE child_id = ?",
		int32(command), childID)
	return err
}

// TakeCommands returns the login's pending commands in the order they were added and deletes
// them: a command is handed out once.
func (tx *Tx) TakeCommands(loginID int64) ([]screentimev1.Command, error) {
	rows, err := tx.tx.QueryContext(tx.ctx, "SELECT command FROM commands WHERE login_id = ? ORDER BY id", loginID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var commands []screentimev1.Command
	for rows.Next() {
		var command int32
		if err := rows.Scan(&command); err != nil {
			return nil, err
		}
		commands = append(commands, screentimev1.Command(command))
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(commands) == 0 {
		return nil, nil
	}
	_, err = tx.tx.ExecContext(tx.ctx, "DELETE FROM commands WHERE login_id = ?", loginID)
	return commands, err
}

// UnlinkLogin removes a login with its reported usage, hourly use and pending commands.
func (tx *Tx) UnlinkLogin(loginID int64) error {
	for _, query := range []string{
		"DELETE FROM usage WHERE login_id = ?",
		"DELETE FROM hour_usage WHERE login_id = ?",
		"DELETE FROM commands WHERE login_id = ?",
		"DELETE FROM logins WHERE id = ?",
	} {
		if _, err := tx.tx.ExecContext(tx.ctx, query, loginID); err != nil {
			return err
		}
	}
	return nil
}

// RemoveComputer removes a computer and its logins; its token stops working.
func (tx *Tx) RemoveComputer(computerID int64) error {
	logins, err := tx.LoginsOfComputer(computerID)
	if err != nil {
		return err
	}
	for _, login := range logins {
		if err := tx.UnlinkLogin(login.ID); err != nil {
			return err
		}
	}
	if _, err := tx.tx.ExecContext(tx.ctx, "DELETE FROM computer_events WHERE computer_id = ?", computerID); err != nil {
		return err
	}
	_, err = tx.tx.ExecContext(tx.ctx, "DELETE FROM computers WHERE id = ?", computerID)
	return err
}

const passwordHashKey = "password_hash"

// PasswordHash returns the bcrypt hash of the web page's master password, or "" if none is set.
func (tx *Tx) PasswordHash() (string, error) {
	var hash string
	err := tx.tx.QueryRowContext(tx.ctx, "SELECT value FROM settings WHERE key = ?", passwordHashKey).Scan(&hash)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return hash, err
}

// SetPasswordHash stores the bcrypt hash of the web page's master password.
func (tx *Tx) SetPasswordHash(hash string) error {
	_, err := tx.tx.ExecContext(tx.ctx, `
		INSERT INTO settings (key, value) VALUES (?, ?)
		ON CONFLICT (key) DO UPDATE SET value = excluded.value`, passwordHashKey, hash)
	return err
}
