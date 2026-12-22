import type {
  DuplicateDiscs,
  MergedDuplicates,
  Webhook,
  WebhookDeliveryPage,
  WebhookInput,
  WebhookTestResult,
  StorageHistoryPoint,
  StorageSnapshot,
  StorageVolumeInput,
  AuditFilters,
  CancelOutcome,
  JobKind,
  JobsPage,
  JobState,
  JobsSummary,
  AuditPage,
  CreateUserRequest,
  DeleteUserResponse,
  ManagedUser,
  UpdateUserRequest,
  SettingsResponse,
  CancelResponse,
  CountResponse,
  StorageHistoryResponse,
  WebhookListResponse
} from './types';
import { requestResponse, requestJson, requestNoContent } from './http';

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
  // The days are the reader's: the server reads them in the browser's time zone.
  if (params.has('from') || params.has('to')) {
    params.set('tz', Intl.DateTimeFormat().resolvedOptions().timeZone);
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
  return requestJson<AuditPage>(`/audit?${params.toString()}`, { withAuth: true });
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
  return requestJson<JobsSummary>('/jobs/summary', { withAuth: true });
}

/** Lists the background work of kind in state (administrators only). */
export function listJobs(state: JobState, kind: JobKind, cursor?: string, limit = 50): Promise<JobsPage> {
  const params = new URLSearchParams({ state, kind, limit: String(limit) });
  if (cursor) {
    params.set('cursor', cursor);
  }
  return requestJson<JobsPage>(`/jobs?${params.toString()}`, { withAuth: true });
}

/** Queues a failed piece of work again. */
export function retryJob(id: string): Promise<void> {
  return requestNoContent(`/jobs/${encodeURIComponent(id)}/retry`, { method: 'POST', withAuth: true });
}

/** Stops work that has not finished; the outcome says whether it was in time. */
export function cancelJob(id: string): Promise<CancelOutcome> {
  return requestJson<CancelResponse>(`/jobs/${encodeURIComponent(id)}/cancel`, { method: 'POST', withAuth: true }).then((response) => response.outcome);
}

/** Forgets one failure without retrying it. */
export function dismissJob(id: string): Promise<void> {
  return requestNoContent(`/jobs/${encodeURIComponent(id)}`, { method: 'DELETE', withAuth: true });
}

/** Queues every failure of kind again, and returns how many. */
export function retryFailedJobs(kind: JobKind): Promise<number> {
  return requestJson<CountResponse>(`/jobs/failed/retry?kind=${kind}`, { method: 'POST', withAuth: true }).then((response) => response.count);
}

/** Forgets every failure of kind, and returns how many. */
export function clearFailedJobs(kind: JobKind): Promise<number> {
  return requestJson<CountResponse>(`/jobs/failed?kind=${kind}`, { method: 'DELETE', withAuth: true }).then((response) => response.count);
}

/** Lists the webhooks; administrators only. */
export function listWebhooks(): Promise<Webhook[]> {
  return requestJson<WebhookListResponse>('/webhooks', { withAuth: true }).then((response) => response.items);
}

/** Adds a webhook; a generic one comes back with its signing secret, this once. */
export function createWebhook(input: WebhookInput): Promise<Webhook> {
  return requestJson<Webhook>('/webhooks', {
    method: 'POST',
    withAuth: true,
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(input)
  });
}

/** Changes the fields input names. */
export function updateWebhook(id: string, input: WebhookInput): Promise<Webhook> {
  return requestJson<Webhook>(`/webhooks/${encodeURIComponent(id)}`, {
    method: 'PATCH',
    withAuth: true,
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(input)
  });
}

export function deleteWebhook(id: string): Promise<void> {
  return requestNoContent(`/webhooks/${encodeURIComponent(id)}`, { method: 'DELETE', withAuth: true });
}

/** Gives a generic webhook a new signing secret, returned this once. */
export function rotateWebhookSecret(id: string): Promise<Webhook> {
  return requestJson<Webhook>(`/webhooks/${encodeURIComponent(id)}/rotate-secret`, { method: 'POST', withAuth: true });
}

/** Sends a test notification now and says how it went. */
export function testWebhook(id: string): Promise<WebhookTestResult> {
  return requestJson<WebhookTestResult>(`/webhooks/${encodeURIComponent(id)}/test`, { method: 'POST', withAuth: true });
}

export function listWebhookDeliveries(id: string, cursor?: string, limit = 20): Promise<WebhookDeliveryPage> {
  const params = new URLSearchParams({ limit: String(limit) });
  if (cursor) {
    params.set('cursor', cursor);
  }
  return requestJson<WebhookDeliveryPage>(`/webhooks/${encodeURIComponent(id)}/deliveries?${params.toString()}`, { withAuth: true });
}

/** Sends a failed delivery again. */
export function retryWebhookDelivery(id: number): Promise<void> {
  return requestNoContent(`/webhooks/deliveries/${id}/retry`, { method: 'POST', withAuth: true });
}

/** The storage volumes and what fills them; administrators only. */
export function getStorage(): Promise<StorageSnapshot> {
  return requestJson<StorageSnapshot>('/storage', { withAuth: true });
}

/** Each volume's space on each of the last days, oldest first. */
export function getStorageHistory(days = 90): Promise<StorageHistoryPoint[]> {
  return requestJson<StorageHistoryResponse>(`/storage/history?days=${days}`, { withAuth: true }).then((response) => response.items);
}

/** The discs stored twice, and the space merging them frees; administrators only. */
export function getDuplicateDiscs(): Promise<DuplicateDiscs> {
  return requestJson<DuplicateDiscs>('/storage/duplicates', { withAuth: true });
}

/** Keeps one copy of each disc stored twice, and deletes the other. */
export function mergeDuplicateDiscs(): Promise<MergedDuplicates> {
  return requestJson<MergedDuplicates>('/storage/duplicates/merge', { method: 'POST', withAuth: true });
}

function sendStorage(path: string, method: string, input?: StorageVolumeInput): Promise<StorageSnapshot> {
  return requestJson<StorageSnapshot>(path, {
    method,
    withAuth: true,
    ...(input ? { headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(input) } : {})
  });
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
