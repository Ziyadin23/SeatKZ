// Shared by the two k6 scripts.
import http from 'k6/http';
import { fail } from 'k6';

// With APIS=2 there are two programs, and the virtual users are shared out between them.
const hosts = __ENV.API_URLS.split(',');
export const HOST = hosts[__VU % hosts.length];
export const API = `${HOST}/api/v1`;

export const JSON_BODY = { headers: { 'Content-Type': 'application/json' } };

// The development login: the same name is always the same student. It returns the
// session token and also leaves the cookie in this virtual user's cookie jar.
export function logIn(name) {
  const res = http.post(`${API}/auth/dev-login`, JSON.stringify({ name }), JSON_BODY);
  if (res.status !== 200) fail(`logging in ${name}: ${res.status} ${res.body}`);
  return res.cookies.seatkz_session[0].value;
}
