import { strict as assert } from 'node:assert';
import { timelineClock } from '../reference/inker/backend/src/common/timeline-clock';

const zone = 'America/Los_Angeles';
const at = (time: string) => timelineClock(new Date(`2026-10-06T${time}-07:00`), zone);
assert.equal(at('06:00:00').offset, 0);
assert.equal(at('15:00:00').offset, 595);
assert.equal(at('23:59:00').offset, 1190 * 1079 / 1080);
assert.equal(at('05:59:00'), null);
assert.equal(at('00:00:00'), null);
assert.equal(at('15:30:00').hourAngle, 105);
assert.equal(at('15:30:00').minuteAngle, 180);
assert.equal(timelineClock(new Date('2026-10-06T22:00:00Z'), zone).offset, 595);
assert.equal(timelineClock(new Date('2026-10-06T22:00:00Z'), zone, 1050).offset, 525);
assert.equal(timelineClock(new Date('2026-10-06T13:00:00Z'), zone, 1050).offset, 0);
console.log('Clock geometry PASS: 6 AM, midpoint, midnight, timezone and hands.');
