// What the weekly rules editor does with a day, without the page: the text of a day's summary and
// copying one day onto another. A day is { budget, mode, allowed, denied }: the budget as typed,
// the mode "all" or "selected" for the allowed times, and windows as { start, end } texts, the way
// the form fields hold them. scripts/test-js.sh tests this with node.
const RulesModel = (() => {
  // In node (the tests) clock.js is a module; in the browser it is a global of the same name.
  const clock = typeof module !== 'undefined' ? require('./clock.js') : Clock;

  // A row with both times empty is an unused row of the editor; the server skips it too.
  const usedWindows = (windows) => windows.filter((window) => window.start.trim() !== '' || window.end.trim() !== '');

  // The budget as a short text: "2 h", "1 h 30", "45 min", "?" for what is no number of minutes.
  const budgetText = (text) => {
    const minutes = /^[0-9]+$/.test(text.trim()) ? Number(text) : null;
    if (minutes === null) {
      return '?';
    }
    const hours = Math.floor(minutes / 60);
    const rest = minutes % 60;
    if (hours === 0) {
      return rest === 0 ? '0' : `${rest} min`;
    }
    return rest === 0 ? `${hours} h` : `${hours} h ${rest}`;
  };

  // A time without what it does not need: "9" for 09:00, "9:30", "24" for 24:00; the text as it is
  // when it is no time.
  const shortTime = (text) => {
    const minutes = clock.parse(text, true);
    if (minutes === null) {
      return text.trim() || '?';
    }
    const hour = Math.floor(minutes / 60);
    return minutes % 60 === 0 ? String(hour) : `${hour}:${clock.format(minutes).slice(3)}`;
  };

  // The summary of a day: its budget (without spaces, to fit a button of a phone's width), a hint
  // for the allowed times, the number of blocked windows, and all of it in words for a screen reader.
  const summarize = (day) => {
    const allowed = usedWindows(day.allowed);
    let hint = 'all day';
    if (day.mode === 'selected') {
      if (allowed.length === 0) {
        hint = 'no window';
      } else if (allowed.length === 1) {
        hint = `${shortTime(allowed[0].start)}–${shortTime(allowed[0].end)}`;
      } else {
        hint = `${allowed.length} windows`;
      }
    }
    const blocked = usedWindows(day.denied).length;
    const budget = budgetText(day.budget);
    const spoken = [budget === '?' ? 'budget not a number' : `budget ${budget}`, `allowed ${hint}`];
    if (blocked > 0) {
      spoken.push(`${blocked} blocked ${blocked === 1 ? 'window' : 'windows'}`);
    }
    return { budget: budget.replaceAll(' ', ''), hint, blocked, spoken: spoken.join(', ') };
  };

  // The target day after copying from the source: the budget and the windows (the mode of the
  // allowed times with the allowed and blocked windows) each only if asked for.
  const copyDay = (source, target, { budget, windows }) => {
    const copyRows = (rows) => rows.map((row) => ({ ...row }));
    return {
      budget: budget ? source.budget : target.budget,
      mode: windows ? source.mode : target.mode,
      allowed: windows ? copyRows(source.allowed) : target.allowed,
      denied: windows ? copyRows(source.denied) : target.denied,
    };
  };

  return { summarize, copyDay, budgetText, shortTime };
})();

if (typeof module !== 'undefined') {
  module.exports = RulesModel;
}
