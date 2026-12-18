/** The API's address, the stored session and its refresh, and the requests every module sends. */
import { browser } from '$app/env';
import type {
  ApiError,
  DownloadLink,
  SessionResponse
} from './types';
import { ApiClientError, parseApiErrorPayload } from './errors';
import {
  parseSessionResponse
} from './schemas';

export const API_BASE_URL = (import.meta.env.VITE_API_BASE_URL ?? '/api/v1').replace(/\/$/, '');
const SESSION_STORAGE_KEY = 'retroxide.session';
let refreshInFlight: Promise<boolean> | null = null;

type StoredSession = Pick<SessionResponse, 'access_token' | 'refresh_token'> & {
  expiresAt: number;
};

type ApiRequestOptions = RequestInit & {
  withAuth?: boolean;
};

export function createApiUrl(path: string): string {
  return `${API_BASE_URL}${path}`;
}

export function readStoredSession(): StoredSession | null {
  if (!browser) {
    return null;
  }

  // A session kept for this tab wins over one remembered on the device.
  const rawSession = sessionStorage.getItem(SESSION_STORAGE_KEY) ?? deviceStorage()?.getItem(SESSION_STORAGE_KEY);
  if (!rawSession) {
    return null;
  }

  try {
    const parsed = JSON.parse(rawSession) as Partial<StoredSession>;
    if (
      typeof parsed.access_token !== 'string' ||
      parsed.access_token.length === 0 ||
      typeof parsed.refresh_token !== 'string' ||
      parsed.refresh_token.length === 0 ||
      typeof parsed.expiresAt !== 'number'
    ) {
      return null;
    }

    return {
      access_token: parsed.access_token,
      refresh_token: parsed.refresh_token,
      expiresAt: parsed.expiresAt
    };
  } catch {
    return null;
  }
}

/** The device-wide store a remembered session lives in, when the browser allows it. */
function deviceStorage(): Storage | null {
  try {
    return globalThis.localStorage ?? null;
  } catch {
    return null;
  }
}

/**
 * The store this tab's session is read from: its own tab store when it has one, else the
 * device ("Keep me signed in"). Null without a session.
 */
function sessionSource(): Storage | null {
  if (sessionStorage.getItem(SESSION_STORAGE_KEY) !== null) return sessionStorage;
  const device = deviceStorage();
  return device?.getItem(SESSION_STORAGE_KEY) != null ? device : null;
}

/**
 * Saves a session. With remember, it is kept on the device and survives closing the tab;
 * without, it lasts for this tab only. Leaving remember out (a token refresh) keeps the session
 * where it already is.
 */
export function persistStoredSession(session: SessionResponse, options: { remember?: boolean } = {}): void {
  if (!browser) {
    return;
  }

  const storedSession: StoredSession = {
    access_token: session.access_token,
    refresh_token: session.refresh_token,
    expiresAt: Date.now() + session.expires_in * 1000
  };

  const serialized = JSON.stringify(storedSession);
  if (options.remember === undefined) {
    // A refresh or password change replaces this tab's session where it lives, and leaves any
    // session another tab keeps in the other store alone.
    (sessionSource() ?? sessionStorage).setItem(SESSION_STORAGE_KEY, serialized);
    return;
  }
  const device = deviceStorage();
  if (options.remember && device) {
    device.setItem(SESSION_STORAGE_KEY, serialized);
    sessionStorage.removeItem(SESSION_STORAGE_KEY);
  } else {
    sessionStorage.setItem(SESSION_STORAGE_KEY, serialized);
    device?.removeItem(SESSION_STORAGE_KEY);
  }
}

/**
 * Forgets this tab's session after the server refused it: the store it was read from only, so a
 * tab-only session ending does not sign out tabs that share a remembered one.
 */
export function expireStoredSession(): void {
  if (!browser) {
    return;
  }
  sessionSource()?.removeItem(SESSION_STORAGE_KEY);
}

export function clearStoredSession(): void {
  if (!browser) {
    return;
  }

  sessionStorage.removeItem(SESSION_STORAGE_KEY);
  deviceStorage()?.removeItem(SESSION_STORAGE_KEY);
}

export function hasStoredSession(): boolean {
  return readStoredSession() !== null;
}

export function notifySessionExpired(): void {
  if (browser) {
    window.dispatchEvent(new Event('retroxide:session-expired'));
  }
}

/** The lock that keeps tabs sharing a remembered session from refreshing it at once. */
const REFRESH_LOCK = 'retroxide.session-refresh';

/**
 * Refreshes the session. Tabs that share a remembered session also share its refresh token, and
 * the server treats a refresh token used twice as stolen and ends every session; so refreshes
 * take a lock across tabs, and a tab that finds the token already rotated by another uses the
 * new one instead of refreshing again.
 */
async function performSessionRefresh(): Promise<boolean> {
  const before = readStoredSession();
  if (!before) {
    return false;
  }
  const locks = globalThis.navigator?.locks;
  return locks ? locks.request(REFRESH_LOCK, () => refreshUnlessRotated(before.refresh_token)) : refreshUnlessRotated(before.refresh_token);
}

async function refreshUnlessRotated(expectedRefreshToken: string): Promise<boolean> {
  const session = readStoredSession();
  if (!session) {
    return false;
  }
  if (session.refresh_token !== expectedRefreshToken) {
    return true; // another tab refreshed while this one waited
  }

  try {
    const response = await fetch(createApiUrl('/session/refresh'), {
      method: 'POST',
      headers: { Accept: 'application/json', 'Content-Type': 'application/json' },
      body: JSON.stringify({ refresh_token: session.refresh_token })
    });

    if (!response.ok) {
      return false;
    }

    persistStoredSession(parseSessionResponse(await response.json()));
    return true;
  } catch {
    return false;
  }
}

export function refreshStoredSession(): Promise<boolean> {
  if (!refreshInFlight) {
    const refresh = performSessionRefresh();
    refreshInFlight = refresh;
    void refresh.finally(() => {
      if (refreshInFlight === refresh) refreshInFlight = null;
    });
  }
  return refreshInFlight;
}

/** Refresh this long before expiry, so requests never go out with a token about to lapse. */
const REFRESH_AHEAD_MS = 60_000;

/**
 * Refreshes the session ahead of expiry instead of waiting for a 401. Besides saving a wasted
 * round trip, this keeps a large upload from being sent twice when the token lapses first.
 * A failed refresh is not fatal here: the request proceeds and normal 401 handling applies.
 */
export async function ensureFreshSession(): Promise<void> {
  const session = readStoredSession();
  if (session && session.expiresAt - Date.now() < REFRESH_AHEAD_MS) {
    await refreshStoredSession();
  }
}

function createHeaders(init: ApiRequestOptions | undefined): Headers {
  const headers = new Headers(init?.headers);
  const shouldAttachAuth = init?.withAuth ?? false;

  if (!headers.has('Accept')) {
    headers.set('Accept', 'application/json');
  }

  if (shouldAttachAuth) {
    const session = readStoredSession();
    if (session) {
      headers.set('Authorization', `Bearer ${session.access_token}`);
    }
  }

  return headers;
}

export async function requestResponse(path: string, init?: ApiRequestOptions): Promise<Response> {
  if (init?.withAuth) {
    await ensureFreshSession();
  }
  let response = await fetch(createApiUrl(path), {
    ...init,
    headers: createHeaders(init)
  });

  if (init?.withAuth && response.status === 401 && await refreshStoredSession()) {
    response = await fetch(createApiUrl(path), {
      ...init,
      headers: createHeaders(init)
    });
  }

  if (!response.ok) {
    if (init?.withAuth && response.status === 401) {
      expireStoredSession();
      notifySessionExpired();
    }
    throw await createResponseError(response);
  }
  return response;
}

export async function requestJson<T>(path: string, init?: ApiRequestOptions): Promise<T> {
  return (await requestResponse(path, init).then((response) => response.json())) as T;
}

export async function requestNoContent(path: string, init?: ApiRequestOptions): Promise<void> {
  await requestResponse(path, init);
}

async function createResponseError(response: Response): Promise<ApiClientError> {
  const responseType = response.headers.get('Content-Type') ?? '';

  if (responseType.includes('application/json')) {
    try {
      const payload = parseApiErrorPayload((await response.json()) as ApiError);
      if (payload) {
        return new ApiClientError({
          message: payload.message,
          code: payload.code,
          status: response.status,
          requestId: payload.request_id
        });
      }
    } catch {
      // Fall back to plain text handling below.
    }
  }

  const message = await response.text();
  return new ApiClientError({
    message: message || `API request failed with status ${response.status}`,
    status: response.status
  });
}

export function parseJsonText<T>(payload: string, status: number): T {
  try {
    return JSON.parse(payload) as T;
  } catch {
    throw new Error(`API request failed with status ${status}`);
  }
}

function getXmlHttpRequestErrorMessage(request: XMLHttpRequest): string {
  const payload = request.responseText?.trim();
  if (!payload) {
    return `API request failed with status ${request.status}`;
  }

  try {
    const parsed = JSON.parse(payload) as { message?: unknown };
    if (typeof parsed.message === 'string' && parsed.message.length > 0) {
      return parsed.message;
    }
  } catch {
    // Fall back to returning the raw payload.
  }

  return payload;
}

export function getXmlHttpRequestError(request: XMLHttpRequest): ApiClientError {
  const payload = request.responseText?.trim();
  if (payload) {
    try {
      const parsed = parseApiErrorPayload(JSON.parse(payload) as ApiError);
      if (parsed) {
        return new ApiClientError({
          message: parsed.message,
          code: parsed.code,
          status: request.status,
          requestId: parsed.request_id
        });
      }
    } catch {
      // Fall back to plain text handling below.
    }
  }

  return new ApiClientError({
    message: getXmlHttpRequestErrorMessage(request),
    status: request.status
  });
}

/** Opens a signed download link so the browser streams the file to disk itself. */
export function startDownload(link: DownloadLink): DownloadLink {
  const anchor = document.createElement('a');
  anchor.href = link.url;
  anchor.download = link.filename;
  anchor.rel = 'noopener';
  document.body.append(anchor);
  anchor.click();
  anchor.remove();
  return link;
}
