import type {
  MySQLConnection,
  SetupRequest,
  SetupStatus
} from './types';
import { parseTranslationCatalog, type Locale, type TranslationCatalog } from '#lib/i18n/catalog.js';
import { requestJson, requestNoContent } from './http';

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
