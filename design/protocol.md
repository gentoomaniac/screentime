# Protocol

Decided with the user on 2026-12-29.

## Transport

Protobuf messages over [Connect](https://connectrpc.com): the same `.proto` files and generated
Go code as gRPC, but over plain HTTP. It can be tried with curl, works behind any reverse proxy,
and a phone app can use it later. TLS always ([security.md](security.md)).

## Clients poll

Only clients connect; the server never calls a computer. A client polls every 30 seconds, so a
"lock now" from the web page takes effect within 30 seconds.

Each poll carries the computer's token and, per login on that computer:

- the budget day it reports for, as a string "YYYY-MM-DD";
- the **total** minutes used on that budget day (not a delta), so a lost or repeated report
  changes nothing and after an outage the client just sends its latest totals;
- the minutes of that use that came while the login was not allowed to be used (also a total),
  so the parent can see a child who keeps using a computer after the time is up;
- the minutes used per wall-clock hour of that budget day (hour 0 to 23 in the server's time zone,
  whole minutes, only hours with at least one), also totals, for the statistics (stats.md);
- whether the account has admin rights on the computer (`sudo -l -U <user>`);
- the login's open **time request**, if any (design/applet.md), on the report of its newest budget
  day: a request id (128 random bits in hex, made by the client), the minutes asked for (0 for the
  rest of the budget day), the note and when it was made. The client repeats it in every poll until
  the answer shows it was approved or denied, so a lost poll loses nothing; the server tells
  repeats apart by the id.

Besides the logins, every poll carries **system information** about the computer (T26): host
name, OS name (`PRETTY_NAME` of `/etc/os-release`), kernel release, architecture, CPU model and
number of logical CPUs (`/proc/cpuinfo`), memory (`MemTotal` of `/proc/meminfo`, in bytes), boot
time (`btime` of `/proc/stat`, unix seconds) and the client's version. It is in **every** poll, so
a restarted or reinstalled server learns it at once; a client older than the field sends none and
the server keeps what it has. A field the client cannot read is empty or 0. The server never
trusts it: text is cut to 200 bytes (at a character) and stripped of unprintable characters,
and a number no real computer has (more than 4096 CPUs, more than 1 PiB, a boot time before 2000
or more than a day ahead) is taken as unknown.

Every poll also carries the **mode the client is applying** (`applied_mode`: test or armed) and the
**action events** it has not seen acknowledged (T27, see "Test mode" below).

The answer carries the child's whole rule set, so an offline client can work out any later day
itself with the same rules engine. Per login, by uid:

- the reset time (minutes after midnight);
- the budget per weekday (7 values, in minutes; the shared or the login's own budget); a budget
  day takes the budget of the weekday it starts on;
- the allowed and denied windows per calendar weekday (7 entries, not by budget day), as minutes
  since midnight in the server's time zone (start inclusive, end exclusive, none crossing
  midnight); an empty allowed list means open all day;
- the current budget day, "YYYY-MM-DD" (each child has its own reset time);
- the minutes left on the current budget day as of this answer (extra minutes included);
- the warning times and grace period, and whether desktop sessions are logged out after it
  (otherwise they are only locked; text and SSH sessions always are);
- the active grant, if any: when it ends and whether its time counts toward the budget (see
  `design/rules.md`, Grants); the client keeps it, so a grant works offline until its end;
- the state of the child's current request as the server sees it: its id, pending, approved or
  denied, and for an approved one the minutes of the grant (0 for the rest of the budget day; the
  parent may change what was asked). The client acts only on its own request's id; another login
  of the same child gets the same answer and ignores it;
- pending commands: lock now, log out now.

Weekdays are indexed like Go's `time.Weekday`: 0 is Sunday. At top level the answer names the
server's IANA time zone and the server's time.

Logins that are not linked to a child are absent from the answer; the client treats a missing uid
as unknown and applies no limits. Pending commands are an enum with an `UNSPECIFIED` zero value.
The server clears a command once it has handed it out. If the answer is lost, the command is
lost and the parent sends it again; so a "log out now" never repeats after the child logs back in.
There are no command ids.

The computer's token travels in an `Authorization: Bearer <token>` header, not in the message.

The definition is `proto/screentime/v1/client.proto`; `go generate ./pkg/api` regenerates the Go
code (system `protoc`, plugins pinned in `go.mod`).

## Test mode and the action log

Decided with the user on 2026-12-31 (T27); what the client does in each mode is in
[client.md](client.md), why a child can't change it in [security.md](security.md).

- **Mode:** the answer's `mode` is what the parents chose for the computer: `ARMED` or `TEST`.
  `UNSPECIFIED` (a server older than test mode) means the client keeps the mode it has. The
  client names the mode it really applies in the next poll's `applied_mode`; it can differ from
  the answer's (`--dry-run` forces test mode, and a lost answer leaves the old mode in force), so
  the server never shows a mode as in force before the client confirms it. `UNSPECIFIED` there
  means a client older than test mode, which always enforces.
- **Events:** each thing the client does, or in test mode would do (lock, log out, desktop
  notification, terminal message, login denied), is an `ActionEvent`: a `seq` that counts up per
  computer and is kept by the client, the time, the uid, the kind, whether it was only simulated
  and a short text (the reason, or the notice). Every poll repeats the events not yet
  acknowledged, oldest first, up to 1000 of them; the answer's `acked_event_seq` is the highest seq
  the server has stored, and the client drops its events up to it. The server ignores a
  `(computer, seq)` it already has, so a repeat changes nothing, as with time requests. If the
  queue is full the oldest are dropped and an `EVENTS_DROPPED` event says how many. A client
  that finds `acked_event_seq` above its own counter (its state file was lost) continues
  from there, so new events are not taken for repeats.
- The server keeps events for 30 days and, like system information, never trusts their text.

## Offline

While the server can't be reached, the client is in charge: it counts down from the last minutes
left it received until the budget day rolls over, and applies the last rules it has. After the
rollover it uses the full budget of the new day's weekday, since it can't know what other
computers used. Once back online it reports its totals and
takes the server's answer.
