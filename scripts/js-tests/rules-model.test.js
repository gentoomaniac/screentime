const test = require('node:test');
const assert = require('node:assert/strict');
const RulesModel = require('../../pkg/server/static/rules-model.js');

const day = (overrides = {}) => ({ budget: '120', mode: 'all', allowed: [], denied: [], ...overrides });

test('budgetText', () => {
  assert.equal(RulesModel.budgetText('120'), '2 h');
  assert.equal(RulesModel.budgetText('90'), '1 h 30');
  assert.equal(RulesModel.budgetText('45'), '45 min');
  assert.equal(RulesModel.budgetText('0'), '0');
  assert.equal(RulesModel.budgetText('1440'), '24 h');
  for (const text of ['', 'lots', '-5', '1.5']) {
    assert.equal(RulesModel.budgetText(text), '?', text);
  }
});

test('shortTime drops what a time does not need', () => {
  assert.equal(RulesModel.shortTime('09:00'), '9');
  assert.equal(RulesModel.shortTime('9:30'), '9:30');
  assert.equal(RulesModel.shortTime('24:00'), '24');
  assert.equal(RulesModel.shortTime('00:00'), '0');
  assert.equal(RulesModel.shortTime('9 to'), '9 to');
  assert.equal(RulesModel.shortTime(' '), '?');
});

test('summarize says all day, one window, several windows or none', () => {
  assert.equal(RulesModel.summarize(day()).hint, 'all day');
  const one = day({ mode: 'selected', allowed: [{ start: '09:00', end: '17:30' }] });
  assert.equal(RulesModel.summarize(one).hint, '9–17:30');
  const two = day({ mode: 'selected', allowed: [{ start: '09:00', end: '11:00' }, { start: '15:00', end: '24:00' }] });
  assert.equal(RulesModel.summarize(two).hint, '2 windows');
  assert.equal(RulesModel.summarize(day({ mode: 'selected' })).hint, 'no window');
});

test('summarize leaves out the windows of All day and the unused rows', () => {
  const unused = { start: '', end: '' };
  const hidden = day({ allowed: [{ start: '09:00', end: '11:00' }] });
  assert.equal(RulesModel.summarize(hidden).hint, 'all day');
  assert.equal(RulesModel.summarize(day({ mode: 'selected', allowed: [unused] })).hint, 'no window');
  assert.equal(RulesModel.summarize(day({ denied: [unused, { start: '12:00', end: '13:00' }] })).blocked, 1);
});

test('summarize puts it all in words for a screen reader', () => {
  const summary = RulesModel.summarize(day({ budget: '90', denied: [{ start: '12:00', end: '13:00' }, { start: '18:00', end: '19:00' }] }));
  assert.equal(summary.budget, '1h30');
  assert.equal(summary.spoken, 'budget 1 h 30, allowed all day, 2 blocked windows');
  assert.equal(RulesModel.summarize(day({ budget: 'x' })).spoken, 'budget not a number, allowed all day');
});

test('copyDay copies what is asked for and nothing else', () => {
  const source = day({ budget: '60', mode: 'selected', allowed: [{ start: '09:00', end: '11:00' }], denied: [{ start: '12:00', end: '13:00' }] });
  const target = day({ budget: '180', denied: [{ start: '20:00', end: '21:00' }] });

  assert.deepEqual(RulesModel.copyDay(source, target, { budget: true, windows: false }), { ...target, budget: '60' });
  assert.deepEqual(RulesModel.copyDay(source, target, { budget: false, windows: true }), { ...source, budget: '180' });
  assert.deepEqual(RulesModel.copyDay(source, target, { budget: true, windows: true }), source);
  assert.deepEqual(RulesModel.copyDay(source, target, { budget: false, windows: false }), target);
});

test('copyDay gives the target its own rows', () => {
  const source = day({ mode: 'selected', allowed: [{ start: '09:00', end: '11:00' }] });
  const copy = RulesModel.copyDay(source, day(), { budget: true, windows: true });
  copy.allowed[0].start = '10:00';
  assert.equal(source.allowed[0].start, '09:00');
});
