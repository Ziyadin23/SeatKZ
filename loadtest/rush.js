// The rush: 500 logged-in students press Register at the same instant, and each
// presses twice at once. Meanwhile a few other people keep using the site.
// run.sh starts it and computes the numbers from the lt_ metrics in SQL.
import http from 'k6/http';
import { check, fail, sleep } from 'k6';
import exec from 'k6/execution';
import { Trend } from 'k6/metrics';
import { API, HOST, JSON_BODY, logIn } from './common.js';

const STUDENTS = 500;
const SEATS = 100;
const OTHER_RATE = 20; // requests a second of each of the other people's three kinds

const LOGIN_S = 6; // for everyone to log in, before anything is measured
const BEFORE_S = 5; // the other people alone: what "normal" looks like
const AFTER_S = 8; // they keep going this long after the press; the rush must fit in it

const goAtMs = new Trend('lt_go_at'); // the instant of the press, ms since 1970
const firedMs = new Trend('lt_fired_ms'); // how long after it a student really pressed
const pressMs = new Trend('lt_press_ms'); // one request, with the status of its answer
const studentMs = new Trend('lt_student_ms'); // a student's press until both answers
const doneMs = new Trend('lt_done_ms'); // the instant until a student had both answers
const otherMs = new Trend('lt_other_ms'); // one request of the other people

const background = (run) => ({
  executor: 'constant-arrival-rate', // keeps its pace even if the server slows down
  exec: run,
  rate: OTHER_RATE,
  timeUnit: '1s',
  startTime: `${LOGIN_S}s`,
  duration: `${BEFORE_S + AFTER_S}s`,
  preAllocatedVUs: 100, // while the site is slow, this many can be waiting at once
});

export const options = {
  scenarios: {
    rush: { executor: 'per-vu-iterations', exec: 'rush', vus: STUDENTS, iterations: 1 },
    list: background('list'),
    page: background('page'),
    signup: background('signup'),
  },
  // A failed check, or a request k6 couldn't send on time, makes k6 exit with 99.
  thresholds: { checks: ['rate==1'], dropped_iterations: ['count==0'] },
};

export function setup() {
  logIn('Organizer');
  const club = http.post(`${API}/clubs`, JSON.stringify({ name: 'Load test club' }), JSON_BODY);
  if (club.status !== 201) fail(`creating the club: ${club.status} ${club.body}`);

  const newEvent = (title, capacity) => {
    const startsAt = new Date(Date.now() + 7 * 24 * 3600 * 1000).toISOString();
    const res = http.post(
      `${API}/clubs/${club.json('id')}/events`,
      JSON.stringify({ title, location: 'Main hall', startsAt, capacity }),
      JSON_BODY,
    );
    if (res.status !== 201) fail(`creating an event: ${res.status} ${res.body}`);
    return res.json('id');
  };
  const rushEvent = newEvent('The rush', SEATS);
  const otherEvent = newEvent('Another evening', 10000);
  // So that the list of events is a list.
  for (let i = 1; i <= 18; i++) newEvent(`Club evening ${i}`, 50);

  // The other people log in now. Each registration for the other event needs
  // someone who isn't registered for it yet.
  const visitors = [];
  for (let i = 0; i <= OTHER_RATE * (BEFORE_S + AFTER_S); i++) visitors.push(logIn(`Visitor ${i}`));

  return { rushEvent, otherEvent, visitors, goAt: Date.now() + (LOGIN_S + BEFORE_S) * 1000 };
}

export function rush({ rushEvent, goAt }) {
  // Logging in isn't what is being measured, so it shouldn't be a rush of its own.
  sleep(Math.random() * 2);
  logIn(`Student ${exec.scenario.iterationInTest}`);

  // Two presses at once need two open connections. They are opened shortly before
  // the press, because the API closes one that has carried no request after 5 s.
  sleep(Math.max(goAt - Date.now() - 3000 + Math.random() * 2000, 0) / 1000);
  http.batch([`${HOST}/healthz`, `${HOST}/healthz`]);

  const wait = goAt - Date.now();
  check(wait, { 'was ready before the press': (ms) => ms > 0 });
  sleep(Math.max(wait, 0) / 1000);

  const press = ['POST', `${API}/events/${rushEvent}/registration`];
  const fired = Date.now();
  const answers = http.batch([press, press]); // both at once
  const answered = Date.now();

  goAtMs.add(goAt);
  firedMs.add(fired - goAt);
  studentMs.add(answered - fired);
  doneMs.add(answered - goAt);
  for (const res of answers) {
    pressMs.add(res.timings.duration, {
      status: String(res.status),
      connected: String(res.timings.connecting > 0), // had to open a connection first
    });
    check(res, { 'answered with a registration': (r) => r.status === 200 || r.status === 201 });
  }
}

const as = (token) => ({ headers: { Cookie: `seatkz_session=${token}` } });
const anyOf = (list) => list[Math.floor(Math.random() * list.length)];

function other(kind, goAt, send) {
  const sent = Date.now() - goAt; // negative before the press
  const res = send();
  otherMs.add(res.timings.duration, { kind, sent: String(sent), status: String(res.status) });
  check(res, { 'the rest of the site answered': (r) => r.status === 200 || r.status === 201 });
}

export function list({ visitors, goAt }) {
  other('list', goAt, () => http.get(`${API}/events`, as(anyOf(visitors))));
}

export function page({ visitors, otherEvent, goAt }) {
  other('page', goAt, () => http.get(`${API}/events/${otherEvent}`, as(anyOf(visitors))));
}

export function signup({ visitors, otherEvent, goAt }) {
  const visitor = as(visitors[exec.scenario.iterationInTest]);
  other('signup', goAt, () => http.post(`${API}/events/${otherEvent}/registration`, null, visitor));
}
