import type {
  CompletenessFilters,
  DatFile,
  DatListing,
  MissingPage,
  PlatformCompleteness
} from './types';
import {
  parseCompleteness,
  parseDatFile,
  parseDatListing,
  parseMissingPage
} from './schemas';
import { requestResponse, requestJson, requestNoContent } from './http';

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
