/**
 * Carries the page somebody was trying to reach through the sign-in detour.
 *
 * Arriving straight at a published application without a session - a link in
 * an email, a bookmark - the proxy sends the browser to the platform to sign
 * in. Once that is done the person must land on the application they asked
 * for, not on the home page, or the link simply does not work for anyone who
 * was not already signed in.
 *
 * It is kept in sessionStorage rather than in the URL because the OIDC
 * round-trip discards the query string: the adapter is handed `origin + '/'`
 * as its callback, deliberately, so that a deep or stateful URL cannot grow
 * past Keycloak's limit. sessionStorage survives that round-trip in the same
 * tab and is gone when the tab closes, which is exactly the lifetime wanted.
 *
 * Storage can throw rather than return null - a browser set to block site
 * data does that - so every access is guarded. Losing the destination means
 * landing on the home page, which is the old behaviour, not a failure.
 */

const KEY = 'noryx.returnTo';

/**
 * A path this application may send the browser to.
 *
 * Only a local path, never an absolute URL: a value arriving from a query
 * string is attacker-controlled, and "sign in, then get sent anywhere" is an
 * open redirect. `//host` and `/\host` are rejected too - both are read as a
 * protocol-relative URL by browsers, so a leading slash alone proves nothing.
 */
export function safeLocalPath(value: string | null | undefined): string | null {
  const target = (value ?? '').trim();
  if (!target.startsWith('/')) return null;
  if (target.startsWith('//') || target.startsWith('/\\')) return null;
  if (target.includes('://')) return null;
  return target;
}

/**
 * Takes the destination off the URL and remembers it.
 *
 * The query string is cleaned on the way through so that a reload, or the
 * address bar being shared, does not carry a stale destination around. Called
 * before the OIDC flow starts, because that is the last moment the query is
 * still there.
 */
export function captureReturnTo(): void {
  if (typeof window === 'undefined') return;
  const url = new URL(window.location.href);
  const target = safeLocalPath(url.searchParams.get('returnTo'));
  if (!target) return;
  try {
    window.sessionStorage.setItem(KEY, target);
  } catch {
    // Nothing to do: without storage the person lands on the home page.
  }
  url.searchParams.delete('returnTo');
  window.history.replaceState(null, '', url.pathname + url.search + url.hash);
}

/** The remembered destination, read once and dropped. */
export function takeReturnTo(): string | null {
  if (typeof window === 'undefined') return null;
  try {
    const stored = window.sessionStorage.getItem(KEY);
    window.sessionStorage.removeItem(KEY);
    return safeLocalPath(stored);
  } catch {
    return null;
  }
}
