// Clock times as minutes after midnight, for the time picker and the rules editor. No DOM here, so
// scripts/test-js.sh can test it with node. The server accepts the same times (windows.go).
const Clock = (() => {
  const MINUTES_PER_DAY = 1440;

  // "9:05" and "09:05" are 545. "24:00" is the end of the day, 1440, and only where allowEndOfDay
  // says so. Anything else is null.
  const parse = (text, allowEndOfDay = false) => {
    const match = /^([0-9]{1,2}):([0-9]{2})$/.exec(text.trim());
    if (!match) {
      return null;
    }
    const minutes = Number(match[1]) * 60 + Number(match[2]);
    if (Number(match[2]) > 59 || minutes > MINUTES_PER_DAY || (minutes === MINUTES_PER_DAY && !allowEndOfDay)) {
      return null;
    }
    return minutes;
  };

  const pad = (number) => String(number).padStart(2, '0');

  const format = (minutes) => `${pad(Math.floor(minutes / 60))}:${pad(minutes % 60)}`;

  // The time after stepping its hour or minute part by delta. Each part wraps around by itself:
  // 23:59 steps to 00:59 by the hour and to 23:00 by the minute. Where 24:00 is allowed it is the
  // hour after 23 and has no minutes.
  const step = (minutes, part, delta, allowEndOfDay = false) => {
    const hours = allowEndOfDay ? 25 : 24;
    const wrap = (value, size) => (((value + delta) % size) + size) % size;
    const hour = Math.floor(minutes / 60);
    const minute = minutes % 60;
    if (part === 'hour') {
      const next = wrap(hour, hours);
      return next === 24 ? MINUTES_PER_DAY : next * 60 + minute;
    }
    return hour === 24 ? minutes : hour * 60 + wrap(minute, 60);
  };

  return { parse, format, step };
})();

if (typeof module !== 'undefined') {
  module.exports = Clock;
}
