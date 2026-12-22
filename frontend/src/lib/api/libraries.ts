import type {
  Library
} from './types';
import { requestJson, requestNoContent } from './http';

/** The signed-in user's libraries (everyone's, for administrators), by name. */
export async function listLibraries(): Promise<Library[]> {
  const libraries = await requestJson<Library[]>('/library', { withAuth: true });
  return libraries.sort((a, b) => a.name.localeCompare(b.name) || a.library_id.localeCompare(b.library_id));
}

export function createLibrary(name: string): Promise<Library> {
  return requestJson<Library>('/library', {
    method: 'POST',
    withAuth: true,
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ name })
  });
}

export function renameLibrary(libraryId: string, name: string): Promise<Library> {
  return requestJson<Library>(`/library/${encodeURIComponent(libraryId)}`, {
    method: 'PATCH',
    withAuth: true,
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ name })
  });
}

/** Deletes a library; its ROMs stay in the catalog. */
export function deleteLibrary(libraryId: string): Promise<void> {
  return requestNoContent(`/library/${encodeURIComponent(libraryId)}`, { method: 'DELETE', withAuth: true });
}
