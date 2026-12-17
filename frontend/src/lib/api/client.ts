import { browser } from '$app/env';

import type {
  Library,
  Webhook,
  WebhookDeliveryPage,
  WebhookInput,
  WebhookTestResult,
  StorageHistoryPoint,
  StorageSnapshot,
  StorageVolumeInput,
  CompletenessFilters,
  DatFile,
  DatListing,
  DatStatus,
  MissingPage,
  PlatformCompleteness,
  AuditFilters,
  BulkAction,
  BulkPreview,
  BulkResult,
  RomSelection,
  CancelOutcome,
  JobKind,
  JobsPage,
  JobState,
  JobsSummary,
  AuditPage,
  Bios,
  SharePreview,
  BiosLabels,
  BiosUploadOptions,
  ApiError,
  DownloadLink,
  Appearance,
  Bootstrap,
  CreateUserRequest,
  DeleteUserResponse,
  ManagedUser,
  UpdateUserRequest,
  Platform,
  Profile,
  SettingsResponse,
  UpdateProfileRequest,
  UpdateProfileResponse,
  LoginRequest,
  MySQLConnection,
  RomDetail,
  RomListResponse,
  SessionResponse,
  SetupRequest,
  SetupStatus,
  UploadAcceptedResponse,
  UploadStatusResponse,
  UpdateRomRequest,
  DownloadFormat,
  UploadOptions
} from './types';

import { parseTranslationCatalog, type Locale, type TranslationCatalog } from '#lib/i18n/catalog.js';
import { ApiClientError, parseApiErrorPayload } from './errors';
import {
  parseAuditPage,
  parseBulkDownloadToken,
  parseBulkPreview,
  parseBulkResult,
  parseCancelOutcome,
  parseCount,
  parseJobsPage,
  parseJobsSummary,
  parseRomListResponse,
  parseSessionResponse,
  parseUploadAcceptedResponse,
  parseWebhook,
  parseWebhookDeliveryPage,
  parseWebhookList,
  parseWebhookTestResult,
  parseStorageHistory,
  parseStorageSnapshot,
  parseCompleteness,
  parseDatFile,
  parseDatListing,
  parseMissingPage,
  parseLibrary,
  parseLibraries
} from './schemas';

const API_BASE_URL = (import.meta.env.VITE_API_BASE_URL ?? '/api/v1').replace(/\/$/, '');
const SESSION_STORAGE_KEY = 'retroxide.session';
let refreshInFlight: Promise<boolean> | null = null;

type StoredSession = Pick<SessionResponse, 'access_token' | 'refresh_token'> & {
  expiresAt: number;
};

type ApiRequestOptions = RequestInit & {
  withAuth?: boolean;
};

function createApiUrl(path: string): string {
  return `${API_BASE_URL}${path}`;
}

function readStoredSession(): StoredSession | null {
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
function expireStoredSession(): void {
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

function notifySessionExpired(): void {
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

function refreshStoredSession(): Promise<boolean> {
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
async function ensureFreshSession(): Promise<void> {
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

async function requestResponse(path: string, init?: ApiRequestOptions): Promise<Response> {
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

async function requestJson<T>(path: string, init?: ApiRequestOptions): Promise<T> {
  return (await requestResponse(path, init).then((response) => response.json())) as T;
}

async function requestNoContent(path: string, init?: ApiRequestOptions): Promise<void> {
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

function parseJsonText<T>(payload: string, status: number): T {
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

function getXmlHttpRequestError(request: XMLHttpRequest): ApiClientError {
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

export async function checkHealth(): Promise<boolean> {
  const response = await fetch('/health', { method: 'GET' });
  if (!response.ok) {
    return false;
  }

  const body = await response.text();
  return body.trim().toLowerCase() === 'ok';
}

export function getSetupStatus(): Promise<SetupStatus> {
  return requestJson<SetupStatus>('/setup');
}

export function testMySQLConnection(connection: MySQLConnection): Promise<void> {
  return requestNoContent('/setup/mysql/test', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(connection)
  });
}

export function completeSetup(payload: SetupRequest): Promise<void> {
  return requestNoContent('/setup', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(payload)
  });
}

export async function fetchCatalog(locale: Locale): Promise<TranslationCatalog> {
  return parseTranslationCatalog(await requestJson<unknown>(`/i18n/${encodeURIComponent(locale)}`));
}

/** Server-side ROM list filters: exact platform and case-insensitive search. */
/** A library order: by ID (the default, when absent), or a field in either direction. */
export type RomSortField = 'title' | 'release' | 'publisher' | 'genre';
export type RomSortOrder = 'asc' | 'desc';

export type RomListFilters = {
  platform?: string;
  q?: string;
  sort?: RomSortField;
  order?: RomSortOrder;
  /** A verification status, or pending (not checked) or flagged (a flagged game). */
  verification?: DatStatus | 'flagged';
  /** A library's ID, keeping the ROMs in it. */
  library?: string;
};

export function listRoms(limit = 10, cursor?: string, filters: RomListFilters = {}): Promise<RomListResponse> {
  const params = new URLSearchParams({ limit: String(limit) });
  if (cursor) {
    params.set('cursor', cursor);
  }
  if (filters.platform) {
    params.set('platform', filters.platform);
  }
  if (filters.q) {
    params.set('q', filters.q);
  }
  if (filters.sort) {
    params.set('sort', filters.sort);
    params.set('order', filters.order ?? 'asc');
  }
  if (filters.verification) {
    params.set('verification', filters.verification);
  }
  if (filters.library) {
    params.set('library', filters.library);
  }

  return requestJson<unknown>(`/rom?${params.toString()}`, { withAuth: true }).then(parseRomListResponse);
}

export function getProfile(): Promise<Profile> {
  return requestJson<Profile>('/me', { withAuth: true });
}

/** Updates the profile; after a password change, keeps this tab signed in with the new session. */
export async function updateProfile(payload: UpdateProfileRequest): Promise<Profile> {
  const response = await requestJson<UpdateProfileResponse>('/me', {
    method: 'PATCH',
    withAuth: true,
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(payload)
  });
  if (response.session) {
    persistStoredSession(response.session);
  }
  return response.profile;
}

/**
 * Fetches the setup state, the appearance, and (with a stored session) the profile in one
 * request. A stale session is refused with a 401, which clears it like any other request.
 */
export function getBootstrap(): Promise<Bootstrap> {
  return requestJson<Bootstrap>('/bootstrap', { withAuth: hasStoredSession() });
}

/** The presentation settings, such as the interface font; available without signing in. */
export function getAppearance(): Promise<Appearance> {
  return requestJson<Appearance>('/appearance');
}

/** Lists every account (administrators only). */
export async function listUsers(): Promise<ManagedUser[]> {
  const response = await requestJson<{ item: ManagedUser[] }>('/users', { withAuth: true });
  return response.item;
}

export function createUser(payload: CreateUserRequest): Promise<ManagedUser> {
  return requestJson<ManagedUser>('/users', {
    method: 'POST',
    withAuth: true,
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(payload)
  });
}

export function updateUser(userId: string, payload: UpdateUserRequest): Promise<ManagedUser> {
  return requestJson<ManagedUser>(`/users/${encodeURIComponent(userId)}`, {
    method: 'PATCH',
    withAuth: true,
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(payload)
  });
}

/** Deletes an account; its ROMs, libraries, and uploads move to the signed-in administrator. */
export function deleteUser(userId: string): Promise<DeleteUserResponse> {
  return requestJson<DeleteUserResponse>(`/users/${encodeURIComponent(userId)}`, { method: 'DELETE', withAuth: true });
}

/** Signs a user out on every device. */
export function endUserSessions(userId: string): Promise<void> {
  return requestNoContent(`/users/${encodeURIComponent(userId)}/sessions`, { method: 'DELETE', withAuth: true });
}

export function getSettings(): Promise<SettingsResponse> {
  return requestJson<SettingsResponse>('/settings', { withAuth: true });
}

/** Saves settings (administrators only); an empty value restores the default. */
export function updateSettings(values: Record<string, string>): Promise<SettingsResponse> {
  return requestJson<SettingsResponse>('/settings', {
    method: 'PATCH',
    withAuth: true,
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ values })
  });
}

function auditParams(filters: AuditFilters): URLSearchParams {
  const params = new URLSearchParams();
  for (const key of ['action', 'actor', 'from', 'to'] as const) {
    const value = filters[key]?.trim();
    if (value) {
      params.set(key, value);
    }
  }
  return params;
}

/** Lists audit events, newest first (administrators only). */
export function listAuditEvents(filters: AuditFilters = {}, cursor?: string, limit = 50): Promise<AuditPage> {
  const params = auditParams(filters);
  params.set('limit', String(limit));
  if (cursor) {
    params.set('cursor', cursor);
  }
  return requestJson<unknown>(`/audit?${params.toString()}`, { withAuth: true }).then(parseAuditPage);
}

/**
 * Downloads the audit events matching filters as CSV. The export needs the session's token,
 * which a plain link cannot send, so it is fetched and handed back as a file to save.
 */
export async function downloadAuditCsv(filters: AuditFilters = {}): Promise<{ blob: Blob; filename: string }> {
  const query = auditParams(filters).toString();
  const response = await requestResponse(`/audit/export.csv${query ? `?${query}` : ''}`, {
    withAuth: true,
    headers: { Accept: 'text/csv' }
  });
  const disposition = response.headers.get('Content-Disposition') ?? '';
  const filename = /filename="([^"]+)"/.exec(disposition)?.[1] ?? 'retroxide-audit.csv';
  return { blob: await response.blob(), filename };
}

/** Counts the background work by state and kind (administrators only). */
export function getJobsSummary(): Promise<JobsSummary> {
  return requestJson<unknown>('/jobs/summary', { withAuth: true }).then(parseJobsSummary);
}

/** Lists the background work of kind in state (administrators only). */
export function listJobs(state: JobState, kind: JobKind, cursor?: string, limit = 50): Promise<JobsPage> {
  const params = new URLSearchParams({ state, kind, limit: String(limit) });
  if (cursor) {
    params.set('cursor', cursor);
  }
  return requestJson<unknown>(`/jobs?${params.toString()}`, { withAuth: true }).then(parseJobsPage);
}

/** Queues a failed piece of work again. */
export function retryJob(id: string): Promise<void> {
  return requestNoContent(`/jobs/${encodeURIComponent(id)}/retry`, { method: 'POST', withAuth: true });
}

/** Stops work that has not finished; the outcome says whether it was in time. */
export function cancelJob(id: string): Promise<CancelOutcome> {
  return requestJson<unknown>(`/jobs/${encodeURIComponent(id)}/cancel`, { method: 'POST', withAuth: true }).then(parseCancelOutcome);
}

/** Forgets one failure without retrying it. */
export function dismissJob(id: string): Promise<void> {
  return requestNoContent(`/jobs/${encodeURIComponent(id)}`, { method: 'DELETE', withAuth: true });
}

/** Queues every failure of kind again, and returns how many. */
export function retryFailedJobs(kind: JobKind): Promise<number> {
  return requestJson<unknown>(`/jobs/failed/retry?kind=${kind}`, { method: 'POST', withAuth: true }).then(parseCount);
}

/** Forgets every failure of kind, and returns how many. */
export function clearFailedJobs(kind: JobKind): Promise<number> {
  return requestJson<unknown>(`/jobs/failed?kind=${kind}`, { method: 'DELETE', withAuth: true }).then(parseCount);
}

/**
 * Runs a bulk action on many ROMs and reports what was done; adding to or removing from a library
 * names the library.
 */
export function runBulkAction(action: BulkAction, selection: RomSelection, libraryId?: string): Promise<BulkResult> {
  return requestJson<unknown>('/rom/bulk', {
    method: 'POST',
    withAuth: true,
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(libraryId ? { action, selection, library_id: libraryId } : { action, selection })
  }).then(parseBulkResult);
}

/** The signed-in user's libraries (everyone's, for administrators), by name. */
export async function listLibraries(): Promise<Library[]> {
  const libraries = await requestJson<unknown>('/library', { withAuth: true }).then(parseLibraries);
  return libraries.sort((a, b) => a.name.localeCompare(b.name) || a.library_id.localeCompare(b.library_id));
}

export function createLibrary(name: string): Promise<Library> {
  return requestJson<unknown>('/library', {
    method: 'POST',
    withAuth: true,
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ name })
  }).then(parseLibrary);
}

export function renameLibrary(libraryId: string, name: string): Promise<Library> {
  return requestJson<unknown>(`/library/${encodeURIComponent(libraryId)}`, {
    method: 'PATCH',
    withAuth: true,
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ name })
  }).then(parseLibrary);
}

/** Deletes a library; its ROMs stay in the catalog. */
export function deleteLibrary(libraryId: string): Promise<void> {
  return requestNoContent(`/library/${encodeURIComponent(libraryId)}`, { method: 'DELETE', withAuth: true });
}

/** Reports how many ROMs and discs a selection covers, and their size. */
export function previewSelection(selection: RomSelection): Promise<BulkPreview> {
  return requestJson<unknown>('/rom/bulk/preview', {
    method: 'POST',
    withAuth: true,
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ selection })
  }).then(parseBulkPreview);
}

/**
 * Starts a native browser download of a zip of the selected ROMs. A form, unlike a fetch, lets the
 * browser save the zip as it streams; it carries a short-lived token in place of the bearer token,
 * and the selection in its body rather than in a URL. The page stays as it is.
 */
export async function downloadSelection(selection: RomSelection): Promise<void> {
  const token = await requestJson<unknown>('/rom/bulk/download-token', { method: 'POST', withAuth: true }).then(parseBulkDownloadToken);
  const form = document.createElement('form');
  form.method = 'POST';
  form.action = resolveApiLink(createApiUrl('/rom/bulk/download'));
  form.hidden = true;
  for (const [name, value] of [['token', token], ['selection', JSON.stringify(selection)]]) {
    const input = document.createElement('input');
    input.type = 'hidden';
    input.name = name;
    input.value = value;
    form.append(input);
  }
  document.body.append(form);
  try {
    form.submit();
  } finally {
    form.remove();
  }
}

/** Lists every platform Retroxide knows, for choosing one when editing a ROM. */
export async function listPlatformCatalog(): Promise<Platform[]> {
  const response = await requestJson<{ item: Platform[] }>('/platforms/catalog', { withAuth: true });
  return response.item;
}

/** Lists the platforms of the ROMs the current user can see, ordered for display. */
export async function listPlatforms(): Promise<Platform[]> {
  const response = await requestJson<{ item: Platform[] }>('/platforms', { withAuth: true });
  return response.item;
}

export function createSession(payload: LoginRequest): Promise<SessionResponse> {
  return requestJson<unknown>('/session', {
    method: 'POST',
    headers: {
      'Content-Type': 'application/json'
    },
    body: JSON.stringify(payload)
  }).then(parseSessionResponse);
}

export async function logoutSession(): Promise<void> {
  try {
    await requestNoContent('/session', { method: 'DELETE', withAuth: true });
  } finally {
    clearStoredSession();
  }
}

export function getRom(romId: string): Promise<RomDetail> {
  return requestJson<RomDetail>(`/rom/${romId}`, { withAuth: true });
}

export function deleteRom(romId: string): Promise<void> {
  return requestNoContent(`/rom/${romId}`, {
    method: 'DELETE',
    withAuth: true
  });
}

export function updateRom(romId: string, payload: UpdateRomRequest): Promise<RomDetail> {
  return requestJson<RomDetail>(`/rom/${encodeURIComponent(romId)}`, {
    method: 'PATCH',
    withAuth: true,
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(payload)
  });
}

export function uploadRomCover(romId: string, file: File): Promise<RomDetail> {
  const formData = new FormData();
  formData.append('cover', file, file.name);
  return requestJson<RomDetail>(`/rom/${encodeURIComponent(romId)}/cover`, {
    method: 'POST',
    withAuth: true,
    body: formData
  });
}

export function scrapeRom(romId: string): Promise<RomDetail> {
  return requestJson<RomDetail>(`/rom/${encodeURIComponent(romId)}/scrape`, {
    method: 'POST',
    withAuth: true
  });
}

/** Aborts request when signal does, rejecting with the signal's reason; reports if it already has. */
function abortWith(request: XMLHttpRequest, signal: AbortSignal | undefined, reject: (reason: unknown) => void): boolean {
  if (!signal) return false;
  if (signal.aborted) {
    reject(signal.reason);
    return true;
  }
  const abort = () => request.abort();
  signal.addEventListener('abort', abort, { once: true });
  request.addEventListener('abort', () => reject(signal.reason));
  request.addEventListener('loadend', () => signal.removeEventListener('abort', abort));
  return false;
}

/** The path a single-request upload goes to; BIOS options ride in the query string. */
export function uploadPath(bios?: BiosUploadOptions): string {
  if (!bios) return '/upload';
  return `/upload?${new URLSearchParams({ bios: 'true', platform: bios.platform })}`;
}

export function uploadRom(
  file: File,
  onProgress?: (loadedBytes: number, totalBytes: number) => void,
  signal?: AbortSignal,
  bios?: BiosUploadOptions
): Promise<UploadAcceptedResponse> {
  if (!browser) {
    return Promise.reject(new Error('Upload is only available in the browser.'));
  }

  if (!readStoredSession()) {
    return Promise.reject(new Error('Missing stored session token.'));
  }

  const sendUpload = (): Promise<XMLHttpRequest> => new Promise((resolve, reject) => {
    const request = new XMLHttpRequest();
    if (abortWith(request, signal, reject)) return;
    request.open('POST', createApiUrl(uploadPath(bios)));
    request.responseType = 'text';
    request.setRequestHeader('Accept', 'application/json');
    const session = readStoredSession();
    if (!session) {
      reject(new Error('Missing stored session token.'));
      return;
    }
    request.setRequestHeader('Authorization', `Bearer ${session.access_token}`);

    request.upload.addEventListener('progress', (event) => {
      if (!onProgress || !event.lengthComputable) {
        return;
      }

      onProgress(event.loaded, event.total);
    });

    request.addEventListener('load', () => {
      resolve(request);
    });

    request.addEventListener('error', () => {
      reject(new ApiClientError({ message: 'Network request failed' }));
    });

    const formData = new FormData();
    formData.append('file', file, file.name);
    request.send(formData);
  });

  return (async () => {
  await ensureFreshSession();
  let request = await sendUpload();
  if (request.status === 401 && await refreshStoredSession()) request = await sendUpload();
  if (request.status < 200 || request.status >= 300) {
    if (request.status === 401) {
      expireStoredSession();
      notifySessionExpired();
    }
    throw getXmlHttpRequestError(request);
  }
  return parseUploadAcceptedResponse(parseJsonText<unknown>(request.responseText, request.status));
  })();
}

/** An upload sent in parts, which resumes after a dropped connection. */
export type UploadSession = {
  session_id: string;
  size: number;
  /** Bytes received so far: where the next part starts. */
  received: number;
  max_chunk_size: number;
  /** Set once every byte has arrived and the upload was accepted. */
  upload?: UploadAcceptedResponse;
  /** Set once every byte of a disc's file has arrived. */
  part_id?: string;
};

/** Starts an upload sent in parts; with part, the file is one of a disc's files. */
/** The body that starts an upload sent in parts. */
export function sessionRequestBody(file: File, part: boolean, bios?: BiosUploadOptions): Record<string, unknown> {
  const body: Record<string, unknown> = { filename: file.name, size: file.size };
  if (file.type) body.mime_type = file.type;
  if (part) body.part = true;
  if (bios) Object.assign(body, { bios: true, platform: bios.platform });
  return body;
}

export function createUploadSession(file: File, part = false, bios?: BiosUploadOptions): Promise<UploadSession> {
  return requestJson<UploadSession>('/upload/session', {
    method: 'POST',
    withAuth: true,
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(sessionRequestBody(file, part, bios))
  });
}

/** Creates a single-use link that adds a copy of the ROM to whoever opens it first. */
export function createShareLink(romId: string): Promise<{ url: string }> {
  return requestJson<{ url: string }>(`/rom/${encodeURIComponent(romId)}/share`, { method: 'POST', withAuth: true });
}

/** Shows what a share link offers, without using it up. */
export function getSharePreview(token: string): Promise<SharePreview> {
  return requestJson<SharePreview>(`/share/${encodeURIComponent(token)}`, { withAuth: true });
}

export async function fetchShareCover(token: string): Promise<Blob> {
  const response = await requestResponse(`/share/${encodeURIComponent(token)}/cover`, { withAuth: true });
  return response.blob();
}

/** Uses up a share link, adding the ROM to the signed-in person's library. */
export function redeemShareLink(token: string): Promise<{ rom_id: string }> {
  return requestJson<{ rom_id: string }>(`/share/${encodeURIComponent(token)}`, { method: 'POST', withAuth: true });
}

/** Lists a platform's BIOS files, which every user shares. */
export async function listBios(platform: string): Promise<Bios[]> {
  const response = await requestJson<{ items: Bios[] }>(`/bios?${new URLSearchParams({ platform })}`, { withAuth: true });
  return response.items;
}

/** Sets the labels of a BIOS file the known list did not recognize. */
export function labelBios(biosId: string, labels: BiosLabels): Promise<Bios> {
  return requestJson<Bios>(`/bios/${encodeURIComponent(biosId)}`, {
    method: 'PATCH',
    withAuth: true,
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(labels)
  });
}

export function deleteBios(biosId: string): Promise<void> {
  return requestNoContent(`/bios/${encodeURIComponent(biosId)}`, { method: 'DELETE', withAuth: true });
}

/** Starts a native browser download of a BIOS file, named as emulators expect it. */
export async function downloadBios(biosId: string): Promise<DownloadLink> {
  const link = await requestJson<{ url: string; filename: string; expires_in: number }>(
    `/bios/${encodeURIComponent(biosId)}/download-link`,
    { method: 'POST', withAuth: true }
  );
  return startDownload({ url: resolveApiLink(link.url), filename: link.filename, expiresIn: link.expires_in });
}

/** Stores a disc from its sheet and the uploaded parts holding its track files. */
export function assembleDisc(sheetName: string, sheet: string, parts: string[], compress = false): Promise<UploadAcceptedResponse> {
  return requestJson<unknown>('/upload/disc', {
    method: 'POST',
    withAuth: true,
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ sheet_name: sheetName, sheet, parts, compress: compress || undefined })
  }).then(parseUploadAcceptedResponse);
}

/** What the upload page can offer, such as compressing discs to CHD. */
export function getUploadOptions(): Promise<UploadOptions> {
  return requestJson<UploadOptions>('/upload/options', { withAuth: true });
}

/** Asks for a disc kept as tracks to be compressed to CHD in the background. */
export function requestCompression(romId: string, disc?: number): Promise<RomDetail> {
  const query = disc ? `?disc=${disc}` : '';
  return requestJson<RomDetail>(`/rom/${encodeURIComponent(romId)}/compress${query}`, { method: 'POST', withAuth: true });
}

/** Moves every disc of the source ROM onto this one and deletes the source. */
export function mergeRom(romId: string, sourceRomId: string): Promise<RomDetail> {
  return requestJson<RomDetail>(`/rom/${encodeURIComponent(romId)}/merge`, {
    method: 'POST',
    withAuth: true,
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ source_rom_id: sourceRomId })
  });
}

/** Turns one disc into a ROM of its own; resolves with that new ROM. */
export function splitDisc(romId: string, number: number): Promise<RomDetail> {
  return requestJson<RomDetail>(`/rom/${encodeURIComponent(romId)}/discs/${number}/split`, { method: 'POST', withAuth: true });
}

/** Numbers the discs in the order of the file IDs, which must name every disc. */
export function reorderDiscs(romId: string, romFileIds: string[]): Promise<RomDetail> {
  return requestJson<RomDetail>(`/rom/${encodeURIComponent(romId)}/discs/order`, {
    method: 'PUT',
    withAuth: true,
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ rom_file_ids: romFileIds })
  });
}

/** Permanently removes a disc and its files; the server refuses (409) if that number no longer is that file. */
export function removeDisc(romId: string, number: number, romFileId: string): Promise<RomDetail> {
  return requestJson<RomDetail>(`/rom/${encodeURIComponent(romId)}/discs/${number}?rom_file_id=${encodeURIComponent(romFileId)}`, { method: 'DELETE', withAuth: true });
}

export function getUploadSession(sessionId: string): Promise<UploadSession> {
  return requestJson<UploadSession>(`/upload/session/${encodeURIComponent(sessionId)}`, { withAuth: true });
}

/** Reports the file's SHA-256; a ROM the library already has ends the session with a 409. */
export function checkUploadSessionDuplicate(sessionId: string, sha256: string): Promise<void> {
  return requestNoContent(`/upload/session/${encodeURIComponent(sessionId)}/check`, {
    method: 'POST',
    withAuth: true,
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ sha256 })
  });
}

export function cancelUploadSession(sessionId: string): Promise<void> {
  return requestNoContent(`/upload/session/${encodeURIComponent(sessionId)}`, { method: 'DELETE', withAuth: true });
}

/**
 * Sends one part of a session upload, starting at offset. Progress reports the part's bytes.
 * Network failures reject with an ApiClientError without a status.
 */
export function sendUploadPart(
  sessionId: string,
  offset: number,
  part: Blob,
  onProgress?: (loadedBytes: number) => void,
  signal?: AbortSignal
): Promise<UploadSession> {
  const send = (): Promise<XMLHttpRequest> => new Promise((resolve, reject) => {
    const session = readStoredSession();
    if (!session) {
      reject(new Error('Missing stored session token.'));
      return;
    }
    const request = new XMLHttpRequest();
    if (abortWith(request, signal, reject)) return;
    request.open('PATCH', createApiUrl(`/upload/session/${encodeURIComponent(sessionId)}`));
    request.responseType = 'text';
    request.setRequestHeader('Accept', 'application/json');
    request.setRequestHeader('Authorization', `Bearer ${session.access_token}`);
    request.setRequestHeader('Content-Type', 'application/offset+octet-stream');
    request.setRequestHeader('Upload-Offset', String(offset));
    request.upload.addEventListener('progress', (event) => onProgress?.(event.loaded));
    request.addEventListener('load', () => resolve(request));
    request.addEventListener('error', () => reject(new ApiClientError({ message: 'Network request failed' })));
    request.addEventListener('timeout', () => reject(new ApiClientError({ message: 'Network request timed out' })));
    request.send(part);
  });

  return (async () => {
    await ensureFreshSession();
    let request = await send();
    if (request.status === 401 && await refreshStoredSession()) request = await send();
    if (request.status < 200 || request.status >= 300) {
      if (request.status === 401) {
        expireStoredSession();
        notifySessionExpired();
      }
      throw getXmlHttpRequestError(request);
    }
    return parseJsonText<UploadSession>(request.responseText, request.status);
  })();
}

export function uploadStatus(uploadId: string): Promise<UploadStatusResponse> {
  return requestJson<UploadStatusResponse>(`/upload/${encodeURIComponent(uploadId)}`, {
    withAuth: true
  });
}

/**
 * Requests a signed, short-lived download link. Opening it lets the browser stream the file to
 * disk with its own download UI, instead of buffering the whole ROM in page memory.
 */
export async function createDownloadLink(romId: string, format?: DownloadFormat, disc?: number): Promise<DownloadLink> {
  const params = new URLSearchParams();
  if (format) params.set('format', format);
  if (disc) params.set('disc', String(disc));
  const query = params.size ? `?${params}` : '';
  const link = await requestJson<{ url: string; filename: string; expires_in: number }>(
    `/rom/${encodeURIComponent(romId)}/download-link${query}`,
    { method: 'POST', withAuth: true }
  );
  return { url: resolveApiLink(link.url), filename: link.filename, expiresIn: link.expires_in };
}

/**
 * Starts a native browser download of a ROM, in one of the formats its details list (its
 * first when omitted), and returns the link it opened.
 */
export async function downloadRom(romId: string, format?: DownloadFormat, disc?: number): Promise<DownloadLink> {
  return startDownload(await createDownloadLink(romId, format, disc));
}

/** Opens a signed download link so the browser streams the file to disk itself. */
function startDownload(link: DownloadLink): DownloadLink {
  const anchor = document.createElement('a');
  anchor.href = link.url;
  anchor.download = link.filename;
  anchor.rel = 'noopener';
  document.body.append(anchor);
  anchor.click();
  anchor.remove();
  return link;
}

/**
 * Resolves a server-relative link (a download link, a signed image URL) against the API origin,
 * which may differ from the page's.
 */
export function resolveApiLink(path: string): string {
  const pageURL = globalThis.location?.href ?? 'http://localhost';
  return new URL(path, new URL(API_BASE_URL, pageURL)).href;
}

/** Lists the webhooks; administrators only. */
export function listWebhooks(): Promise<Webhook[]> {
  return requestJson<unknown>('/webhooks', { withAuth: true }).then(parseWebhookList);
}

/** Adds a webhook; a generic one comes back with its signing secret, this once. */
export function createWebhook(input: WebhookInput): Promise<Webhook> {
  return requestJson<unknown>('/webhooks', {
    method: 'POST',
    withAuth: true,
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(input)
  }).then(parseWebhook);
}

/** Changes the fields input names. */
export function updateWebhook(id: string, input: WebhookInput): Promise<Webhook> {
  return requestJson<unknown>(`/webhooks/${encodeURIComponent(id)}`, {
    method: 'PATCH',
    withAuth: true,
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(input)
  }).then(parseWebhook);
}

export function deleteWebhook(id: string): Promise<void> {
  return requestNoContent(`/webhooks/${encodeURIComponent(id)}`, { method: 'DELETE', withAuth: true });
}

/** Gives a generic webhook a new signing secret, returned this once. */
export function rotateWebhookSecret(id: string): Promise<Webhook> {
  return requestJson<unknown>(`/webhooks/${encodeURIComponent(id)}/rotate-secret`, { method: 'POST', withAuth: true }).then(parseWebhook);
}

/** Sends a test notification now and says how it went. */
export function testWebhook(id: string): Promise<WebhookTestResult> {
  return requestJson<unknown>(`/webhooks/${encodeURIComponent(id)}/test`, { method: 'POST', withAuth: true }).then(parseWebhookTestResult);
}

export function listWebhookDeliveries(id: string, cursor?: string, limit = 20): Promise<WebhookDeliveryPage> {
  const params = new URLSearchParams({ limit: String(limit) });
  if (cursor) {
    params.set('cursor', cursor);
  }
  return requestJson<unknown>(`/webhooks/${encodeURIComponent(id)}/deliveries?${params.toString()}`, { withAuth: true }).then(parseWebhookDeliveryPage);
}

/** Sends a failed delivery again. */
export function retryWebhookDelivery(id: number): Promise<void> {
  return requestNoContent(`/webhooks/deliveries/${id}/retry`, { method: 'POST', withAuth: true });
}

/** The storage volumes and what fills them; administrators only. */
export function getStorage(): Promise<StorageSnapshot> {
  return requestJson<unknown>('/storage', { withAuth: true }).then(parseStorageSnapshot);
}

/** Each volume's space on each of the last days, oldest first. */
export function getStorageHistory(days = 90): Promise<StorageHistoryPoint[]> {
  return requestJson<unknown>(`/storage/history?days=${days}`, { withAuth: true }).then(parseStorageHistory);
}

function sendStorage(path: string, method: string, input?: StorageVolumeInput): Promise<StorageSnapshot> {
  return requestJson<unknown>(path, {
    method,
    withAuth: true,
    ...(input ? { headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(input) } : {})
  }).then(parseStorageSnapshot);
}

/** Adds a mounted folder as storage; it must be empty, or have been storage here before. */
export function addStorageVolume(input: StorageVolumeInput): Promise<StorageSnapshot> {
  return sendStorage('/storage/volumes', 'POST', input);
}

export function updateStorageVolume(id: string, input: StorageVolumeInput): Promise<StorageSnapshot> {
  return sendStorage(`/storage/volumes/${encodeURIComponent(id)}`, 'PATCH', input);
}

/** Starts moving a volume's files onto the others. */
export function drainStorageVolume(id: string): Promise<StorageSnapshot> {
  return sendStorage(`/storage/volumes/${encodeURIComponent(id)}/drain`, 'POST');
}

/** Stops moving a volume's files; it takes new files again. */
export function undrainStorageVolume(id: string): Promise<StorageSnapshot> {
  return sendStorage(`/storage/volumes/${encodeURIComponent(id)}/undrain`, 'POST');
}

/** Removes an emptied volume; its folder and files are left as they are. */
export function removeStorageVolume(id: string): Promise<StorageSnapshot> {
  return sendStorage(`/storage/volumes/${encodeURIComponent(id)}`, 'DELETE');
}

/** Every DAT, with the platforms in use that have none; administrators only. */
export function getDatFiles(): Promise<DatListing> {
  return requestJson<unknown>('/dat', { withAuth: true }).then(parseDatListing);
}

/**
 * Uploads a No-Intro or Redump DAT (or a zip of one) to replace libretro's for its platform.
 * Without a platform the server tells it from the DAT's name, or answers platform_required.
 */
export function uploadDat(file: File, platform?: string): Promise<DatFile> {
  const formData = new FormData();
  // The platform goes first: the server reads the form in order and imports the file as it arrives.
  if (platform) formData.append('platform', platform);
  formData.append('file', file, file.name);
  return requestJson<unknown>('/dat', { method: 'POST', withAuth: true, body: formData }).then(parseDatFile);
}

/** Deletes an uploaded DAT; its platform goes back to libretro's. */
export function deleteDat(id: number): Promise<void> {
  return requestNoContent(`/dat/${id}`, { method: 'DELETE', withAuth: true });
}

/** Asks libretro for newer DATs now; they import in the background. */
export function refreshDats(): Promise<void> {
  return requestNoContent('/dat/refresh', { method: 'POST', withAuth: true });
}

function completenessParams(filters: CompletenessFilters): URLSearchParams {
  const params = new URLSearchParams();
  if (filters.region) params.set('region', filters.region);
  if (filters.include?.length) params.set('include', filters.include.join(','));
  return params;
}

/** How much of each platform's DAT the library holds: all of it for administrators, your own uploads otherwise. */
export function getCompleteness(filters: CompletenessFilters = {}): Promise<PlatformCompleteness[]> {
  const params = completenessParams(filters);
  return requestJson<unknown>(`/dat/completeness${params.size ? `?${params}` : ''}`, { withAuth: true }).then(parseCompleteness);
}

/** A page of the titles a platform's library lacks, by title. */
export function getMissingGames(platform: string, filters: CompletenessFilters & { q?: string; cursor?: string; limit?: number } = {}): Promise<MissingPage> {
  const params = completenessParams(filters);
  params.set('platform', platform);
  if (filters.q) params.set('q', filters.q);
  if (filters.cursor) params.set('cursor', filters.cursor);
  if (filters.limit) params.set('limit', String(filters.limit));
  return requestJson<unknown>(`/dat/missing?${params}`, { withAuth: true }).then(parseMissingPage);
}

/** A platform's whole missing list, with the same filters and search as the list, as a CSV file. */
export async function downloadMissingCsv(platform: string, filters: CompletenessFilters & { q?: string } = {}): Promise<{ blob: Blob; filename: string }> {
  const params = completenessParams(filters);
  params.set('platform', platform);
  if (filters.q) params.set('q', filters.q);
  const response = await requestResponse(`/dat/missing.csv?${params}`, { withAuth: true, headers: { Accept: 'text/csv' } });
  const disposition = response.headers.get('Content-Disposition') ?? '';
  const filename = /filename="([^"]+)"/.exec(disposition)?.[1] ?? `retroxide-missing-${platform}.csv`;
  return { blob: await response.blob(), filename };
}
