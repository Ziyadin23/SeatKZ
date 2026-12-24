// On the event the rush left behind: 30 students with a seat cancel while 50 new
// ones register, all at the same instant. run.sh picks who cancels.
import http from 'k6/http';
import { check, sleep } from 'k6';
import exec from 'k6/execution';
import { API, logIn } from './common.js';

const CANCELLERS = __ENV.CANCELLERS.split(',');
const NEWCOMERS = 50;

export const options = {
  scenarios: {
    all: { executor: 'per-vu-iterations', vus: CANCELLERS.length + NEWCOMERS, iterations: 1 },
  },
  thresholds: { checks: ['rate==1'] },
};

export function setup() {
  return { goAt: Date.now() + 3000 };
}

export default function ({ goAt }) {
  const i = exec.scenario.iterationInTest;
  const cancels = i < CANCELLERS.length;
  // Logging in also opens the connection that the press then uses.
  logIn(cancels ? CANCELLERS[i] : `Newcomer ${i - CANCELLERS.length}`);

  const wait = goAt - Date.now();
  check(wait, { 'was ready before the press': (ms) => ms > 0 });
  sleep(Math.max(wait, 0) / 1000);

  const url = `${API}/events/${__ENV.RUSH_EVENT}/registration`;
  const res = cancels ? http.del(url) : http.post(url);
  check(res, { 'did what was asked': (r) => r.status === (cancels ? 204 : 201) });
}
