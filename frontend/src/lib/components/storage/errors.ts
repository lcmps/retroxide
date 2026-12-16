import { ApiClientError } from '#lib/api/errors.js';
import { getValidationAwareErrorMessage } from '#lib/helpers/error.js';
import type { TranslateFunction } from '#lib/i18n/helpers.js';

/** Storage refusals say what to do about them, so their words are shown as the server sent them. */
export function storageError(error: unknown, key: string, fallback: string, t: TranslateFunction): string {
	if (error instanceof ApiClientError && error.code === 'conflict' && error.message) {
		return error.message;
	}
	return getValidationAwareErrorMessage(error, key, fallback, t);
}
