const test = require('node:test');
const assert = require('node:assert/strict');
const Clock = require('../../pkg/server/static/clock.js');

test('parse reads HH:MM with one or two hour digits', () => {
  assert.equal(Clock.parse('00:00'), 0);
  assert.equal(Clock.parse('9:05'), 545);
  assert.equal(Clock.parse(' 09:05 '), 545);
  assert.equal(Clock.parse('23:59'), 1439);
});

test('parse refuses what is not a time', () => {
  for (const text of ['', '9', '09:5', '09:60', '24:01', '25:00', 'ab:cd', '+9:00', '-1:00', '09:00:00', '9.30']) {
    assert.equal(Clock.parse(text, true), null, text);
  }
});

test('parse takes 24:00 only as the end of the day', () => {
  assert.equal(Clock.parse('24:00'), null);
  assert.equal(Clock.parse('24:00', false), null);
  assert.equal(Clock.parse('24:00', true), 1440);
  assert.equal(Clock.parse('24:01', true), null);
});

test('format pads and reads back as parsed', () => {
  assert.equal(Clock.format(0), '00:00');
  assert.equal(Clock.format(545), '09:05');
  assert.equal(Clock.format(1440), '24:00');
  for (const minutes of [0, 59, 60, 545, 1439, 1440]) {
    assert.equal(Clock.parse(Clock.format(minutes), true), minutes);
  }
});

test('step wraps each part by itself', () => {
  assert.equal(Clock.step(23 * 60 + 59, 'hour', 1), 59);
  assert.equal(Clock.step(59, 'hour', -1), 23 * 60 + 59);
  assert.equal(Clock.step(23 * 60 + 59, 'minute', 1), 23 * 60);
  assert.equal(Clock.step(23 * 60, 'minute', -1), 23 * 60 + 59);
  assert.equal(Clock.step(9 * 60 + 30, 'hour', 1), 10 * 60 + 30);
  assert.equal(Clock.step(9 * 60 + 30, 'minute', -1), 9 * 60 + 29);
});

test('step passes 24:00 where it is allowed, and then has no minutes', () => {
  assert.equal(Clock.step(23 * 60 + 30, 'hour', 1, true), 1440);
  assert.equal(Clock.step(1440, 'hour', 1, true), 0);
  assert.equal(Clock.step(1440, 'hour', -1, true), 23 * 60);
  assert.equal(Clock.step(1440, 'minute', 1, true), 1440);
  assert.equal(Clock.step(0, 'hour', -1, true), 1440);
  assert.equal(Clock.step(0, 'hour', -1, false), 23 * 60);
});
