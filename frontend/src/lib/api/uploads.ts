import { browser } from '$app/env';
import type {
  Bios,
  BiosLabels,
  BiosUploadOptions,
  DownloadLink,
  UploadAcceptedResponse,
  UploadStatusResponse,
  UploadOptions
} from './types';
import { ApiClientError } from './errors';
import {
  parseUploadAcceptedResponse
} from './schemas';
import { createApiUrl, readStoredSession, expireStoredSession, notifySessionExpired, refreshStoredSession, ensureFreshSession, requestJson, requestNoContent, parseJsonText, getXmlHttpRequestError, startDownload } from './http';
import { resolveApiLink } from './roms';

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
