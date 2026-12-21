import assert from 'node:assert/strict';
import test from 'node:test';

import {
  formatJigglerDuration,
  maxJigglerSeconds,
  parseJigglerDuration
} from '../src/lib/jiggler-duration.ts';

test('duration accepts shorthand, full clock values, legacy hours and unlimited', () => {
  for (const [input, seconds] of [
    ['30m', 1800],
    ['3h', 10800],
    ['55s', 55],
    ['1h30m', 5400],
    [' 2H 3M 4S ', 7384],
    ['90m', 5400],
    ['00:30:00', 1800],
    ['0:00:01', 1],
    ['12', 43200],
    ['0', 0],
    ['00:00:00', 0]
  ]) {
    assert.equal(parseJigglerDuration(input), seconds, input);
  }
});

test('a partial or invalid entry cannot change the limit', () => {
  for (const input of [
    '',
    ' ',
    '1:',
    '00:60:00',
    '00:01:60',
    'h',
    '0.5h',
    '-1',
    '3m4m',
    '2s1h',
    '30min',
    '2147483648',
    '2147483647h1s'
  ]) {
    assert.equal(parseJigglerDuration(input), null, input);
  }
});

test('formatted limits round trip, including durations above 24 hours', () => {
  assert.equal(formatJigglerDuration(55), '00:00:55');
  assert.equal(formatJigglerDuration(1800), '00:30:00');
  assert.equal(formatJigglerDuration(90001), '25:00:01');
  for (const seconds of [0, 59, 60, 3600, 3661, 90001, maxJigglerSeconds]) {
    assert.equal(parseJigglerDuration(formatJigglerDuration(seconds)), seconds);
  }
});
