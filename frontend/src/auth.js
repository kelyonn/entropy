import Keycloak from 'keycloak-js';

const oidcUrl = import.meta.env.VITE_OIDC_URL || '';
const oidcRealm = import.meta.env.VITE_OIDC_REALM || '';
const oidcClientId = import.meta.env.VITE_OIDC_CLIENT_ID || '';

export const oidcConfigured = Boolean(oidcUrl && oidcRealm && oidcClientId);

// True when the identity provider is the bundled local Keycloak, so the UI can
// show the seeded test account.
export const oidcIsLocal = /^https?:\/\/(localhost|127\.0\.0\.1)(:\d+)?\/?$/.test(oidcUrl);

// Tokens live in sessionStorage so a reload keeps the user signed in without
// relying on third-party cookies (the app and Keycloak are on different origins
// locally, and browsers increasingly block cookies in the silent SSO iframe).
const STORAGE_KEY = 'entropy_oidc_tokens_v1';
// How long to wait for Keycloak before falling back to guest mode.
const INIT_TIMEOUT_MS = 6000;
// Refresh the access token when it has less than this many seconds left.
const MIN_VALIDITY_SEC = 60;

let keycloak = null;
let initPromise = null;
const listeners = new Set();

function readStored() {
  try {
    const raw = sessionStorage.getItem(STORAGE_KEY);
    return raw ? JSON.parse(raw) : null;
  } catch {
    return null;
  }
}

function writeStored(kc) {
  try {
    if (kc?.authenticated && kc.token && kc.refreshToken) {
      sessionStorage.setItem(
        STORAGE_KEY,
        JSON.stringify({ token: kc.token, refreshToken: kc.refreshToken, idToken: kc.idToken }),
      );
    } else {
      sessionStorage.removeItem(STORAGE_KEY);
    }
  } catch {
    /* storage unavailable */
  }
}

function userFrom(kc) {
  if (!kc?.authenticated || !kc.token) return null;
  const parsed = kc.tokenParsed || {};
  const id = parsed.preferred_username || parsed.sub || parsed.email || '';
  const name = [parsed.given_name, parsed.family_name].filter(Boolean).join(' ');
  return {
    id,
    email: parsed.email || parsed.preferred_username || id,
    name: name || parsed.name || '',
    token: kc.token,
    provider: 'keycloak',
  };
}

function notify() {
  const user = userFrom(keycloak);
  listeners.forEach((fn) => fn(user));
}

/** Subscribe to sign-in, token refresh, and sign-out. Returns an unsubscribe function. */
export function onAuthChange(fn) {
  listeners.add(fn);
  return () => listeners.delete(fn);
}

function getKeycloak() {
  if (!keycloak) {
    keycloak = new Keycloak({ url: oidcUrl, realm: oidcRealm, clientId: oidcClientId });
    keycloak.onAuthSuccess = () => {
      writeStored(keycloak);
      notify();
    };
    keycloak.onAuthRefreshSuccess = () => {
      writeStored(keycloak);
      notify();
    };
    keycloak.onAuthRefreshError = () => {
      keycloak.clearToken();
    };
    keycloak.onAuthLogout = () => {
      writeStored(null);
      notify();
    };
    keycloak.onTokenExpired = () => {
      keycloak.updateToken(MIN_VALIDITY_SEC).catch(() => keycloak.clearToken());
    };
  }
  return keycloak;
}

function withTimeout(promise, ms) {
  return Promise.race([
    promise,
    new Promise((_, reject) => setTimeout(() => reject(new Error('Sign-in service did not respond.')), ms)),
  ]);
}

/**
 * Initialise the OIDC client once. Resolves when the sign-in state is known:
 * restored from this tab's stored tokens, from a login redirect, or from the
 * Keycloak SSO cookie. Never rejects; an unreachable provider means guest mode.
 */
export function initAuth() {
  if (!oidcConfigured) return Promise.resolve(null);
  if (!initPromise) {
    const kc = getKeycloak();
    const stored = readStored();
    const options = {
      onLoad: 'check-sso',
      pkceMethod: 'S256',
      checkLoginIframe: false,
      silentCheckSsoRedirectUri: `${window.location.origin}/silent-check-sso.html`,
      messageReceiveTimeout: INIT_TIMEOUT_MS - 1000,
    };
    if (stored?.token && stored?.refreshToken) {
      options.token = stored.token;
      options.refreshToken = stored.refreshToken;
      options.idToken = stored.idToken;
    }
    initPromise = withTimeout(kc.init(options), INIT_TIMEOUT_MS)
      .then(() => {
        writeStored(kc);
        return userFrom(kc);
      })
      .catch(() => {
        writeStored(null);
        return null;
      });
  }
  return initPromise;
}

/** Current user with an access token valid for at least a minute, or null. */
export async function currentOIDCUser() {
  if (!oidcConfigured) return null;
  await initAuth();
  const kc = getKeycloak();
  if (!kc.authenticated) return null;
  try {
    await kc.updateToken(MIN_VALIDITY_SEC);
  } catch {
    kc.clearToken();
    return null;
  }
  return userFrom(kc);
}

/** Fresh access token for API and WebSocket calls, or '' for guests. */
export async function accessToken() {
  const user = await currentOIDCUser();
  return user?.token || '';
}

function returnUrl() {
  // Come back to the same page (and the same sandbox, which the server then
  // assigns to the signed-in user), without any leftover OIDC callback state.
  const url = new URL(window.location.href);
  url.hash = '';
  return url.toString();
}

export async function signInWithOIDC() {
  if (!oidcConfigured) throw new Error('Sign-in is not configured for this deployment.');
  await initAuth();
  await getKeycloak().login({ redirectUri: returnUrl() });
}

export async function registerWithOIDC() {
  if (!oidcConfigured) throw new Error('Sign-in is not configured for this deployment.');
  await initAuth();
  await getKeycloak().register({ redirectUri: returnUrl() });
}

export async function signOutFromOIDC() {
  if (!oidcConfigured) return;
  await initAuth();
  const kc = getKeycloak();
  writeStored(null);
  if (kc.authenticated) {
    // Ends the Keycloak session too, then returns to a fresh guest start page.
    await kc.logout({ redirectUri: window.location.origin });
  }
}
