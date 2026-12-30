# Statistics

Decided with the user on 2026-12-30.

The server keeps the history and the child's page shows it as graphs: server-rendered SVG, no
JavaScript, like the rest of the web page. A range switch (7, 30, 90 days, 1 year) is a plain link.

## Graphs on the child's page

- **Daily use vs budget:** a bar per budget day, split by computer, the day's budget (with extra
  minutes) as a line, minutes used after the time was up marked on top.
- **Time of day:** a heatmap of weekday by hour (server time zone): how many minutes were used in
  each hour, averaged over the range.
- **Weekly and monthly totals:** total and average per day for each week and month, as bars, with
  the trend.
- **Requests and grants:** per week, requests made, approved and denied, and the minutes granted
  (counting and not counting).

## Data

- Daily use and overtime per login and budget day: already kept.
- **Per hour:** the client also counts used seconds per wall-clock hour (server time zone, from
  the stored answer) and reports whole minutes per login, budget day and hour, the current and
  previous budget day like the totals; the server keeps the larger value per hour.
  Daylight saving: when the clocks go back, the repeated hour is one slot of at most 60 minutes
  (the client caps it, the server caps what it is sent); the day's hours then add up to less than
  its used minutes. When they go forward, the skipped hour is empty.
- **Requests and grants:** every request and grant is kept as a history row (who, when, span,
  counts or not, approved or denied), not only the open one.

## Settings

- **Retention:** on the web page (settings), default 1 year; choices 90 days, 1 year, 2 years,
  forever. Older history is deleted once a day.
- **Per child on/off:** default on. Off keeps only what enforcement needs (the current and
  previous budget day) and no hourly data; turning it off deletes that child's history after a
  confirm.
