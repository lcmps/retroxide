import type {
  DatStatus,
  BulkAction,
  BulkPreview,
  BulkResult,
  RomSelection,
  SharePreview,
  DownloadLink,
  Platform,
  RomDetail,
  RomListResponse,
  UpdateRomRequest,
  DownloadFormat,
  BulkDownloadTokenResponse,
  ChooseCoverRequest,
  CoverOptionsResponse
} from './types';
import { API_BASE_URL, createApiUrl, requestResponse, requestJson, requestNoContent, startDownload } from './http';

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

  return requestJson<RomListResponse>(`/rom?${params.toString()}`, { withAuth: true });
}

/**
 * Runs a bulk action on many ROMs and reports what was done; adding to or removing from a library
 * names the library.
 */
export function runBulkAction(action: BulkAction, selection: RomSelection, libraryId?: string): Promise<BulkResult> {
  return requestJson<BulkResult>('/rom/bulk', {
    method: 'POST',
    withAuth: true,
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(libraryId ? { action, selection, library_id: libraryId } : { action, selection })
  });
}

/** Reports how many ROMs and discs a selection covers, and their size. */
export function previewSelection(selection: RomSelection): Promise<BulkPreview> {
  return requestJson<BulkPreview>('/rom/bulk/preview', {
    method: 'POST',
    withAuth: true,
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ selection })
  });
}

/**
 * Starts a native browser download of a zip of the selected ROMs. A form, unlike a fetch, lets the
 * browser save the zip as it streams; it carries a short-lived token in place of the bearer token,
 * and the selection in its body rather than in a URL. The page stays as it is.
 */
export async function downloadSelection(selection: RomSelection): Promise<void> {
  const token = await requestJson<BulkDownloadTokenResponse>('/rom/bulk/download-token', { method: 'POST', withAuth: true }).then((response) => response.token);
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

/** Lists the covers the metadata sources have of a ROM; the server downloads them all first. */
export function listCoverOptions(romId: string): Promise<CoverOptionsResponse> {
  return requestJson<CoverOptionsResponse>(`/rom/${encodeURIComponent(romId)}/cover/option`, { withAuth: true });
}

/** Makes one of the listed covers the ROM's cover. */
export function chooseCover(romId: string, optionId: string): Promise<RomDetail> {
  const payload: ChooseCoverRequest = { option_id: optionId };
  return requestJson<RomDetail>(`/rom/${encodeURIComponent(romId)}/cover/option`, {
    method: 'PUT',
    withAuth: true,
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(payload)
  });
}

export function scrapeRom(romId: string): Promise<RomDetail> {
  return requestJson<RomDetail>(`/rom/${encodeURIComponent(romId)}/scrape`, {
    method: 'POST',
    withAuth: true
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

/** Asks for a disc kept as tracks to be compressed to CHD in the background. */
export function requestCompression(romId: string, disc?: number): Promise<RomDetail> {
  const query = disc ? `?disc=${disc}` : '';
  return requestJson<RomDetail>(`/rom/${encodeURIComponent(romId)}/compress${query}`, { method: 'POST', withAuth: true });
}

/** Asks for the hashes stored in a CHD that does not match them to be corrected, in the background. */
export function requestChdRepair(romId: string, disc?: number): Promise<RomDetail> {
  const query = disc ? `?disc=${disc}` : '';
  return requestJson<RomDetail>(`/rom/${encodeURIComponent(romId)}/repair${query}`, { method: 'POST', withAuth: true });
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

/**
 * Resolves a server-relative link (a download link, a signed image URL) against the API origin,
 * which may differ from the page's.
 */
export function resolveApiLink(path: string): string {
  const pageURL = globalThis.location?.href ?? 'http://localhost';
  return new URL(path, new URL(API_BASE_URL, pageURL)).href;
}
