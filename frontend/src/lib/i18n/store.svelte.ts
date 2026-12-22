import { browser } from '$app/env';

import { fetchCatalog } from '#lib/api/client.js';
import { logger } from '#lib/utils/logger.js';

import {
	getPreferredLocale,
	getSupportedLocales,
	normalizeLocale,
	type Locale,
	interpolateTranslation,
	type TranslationCatalog,
	type TranslationValues
} from './catalog';

const LOCALE_STORAGE_KEY = 'retroxide.locale';

/**
 * The shown language's catalog is the only one loaded. Every translation in the code carries its
 * English text, used until the catalog arrives and for any key it lacks, so no English catalog is
 * fetched as a fallback.
 */
type I18nState = {
	locale: Locale;
	desiredLocale: Locale;
	activeCatalog: TranslationCatalog;
	hasExplicitSelection: boolean;
	initialized: boolean;
	initializing: boolean;
};

function readStoredLocale(): string | null {
	if (!browser) {
		return null;
	}

	try {
		return localStorage.getItem(LOCALE_STORAGE_KEY);
	} catch {
		return null;
	}
}

function readBrowserLocale(): string | null {
	if (!browser) {
		return null;
	}

	return navigator.language;
}

/**
 * Caches an explicitly chosen language so the next page load starts in it, before the account's
 * preference has been fetched. A null locale forgets the choice and follows the browser again.
 */
function persistLocale(locale: Locale | null): void {
	if (!browser) {
		return;
	}

	try {
		if (locale) {
			localStorage.setItem(LOCALE_STORAGE_KEY, locale);
		} else {
			localStorage.removeItem(LOCALE_STORAGE_KEY);
		}
	} catch {
		// Storage can be unavailable (private windows); the account preference still applies.
	}
}

const initialLocale = getPreferredLocale(undefined, undefined);

const state = $state<I18nState>({
	locale: initialLocale,
	desiredLocale: initialLocale,
	activeCatalog: {},
	hasExplicitSelection: false,
	initialized: false,
	initializing: false
});

let latestLocaleRequestId = 0;
let pendingInitialization: Promise<void> | null = null;

function getActiveState(): I18nState | null {
	return browser ? state : null;
}

/**
 * Synchronize the active catalog with the desired locale.
 * Uses request IDs to prevent race conditions from concurrent setLocale() calls.
 * If the fetch fails, the English text in the code is shown.
 *
 * @param activeState - The current i18n state
 */
async function syncActiveCatalog(activeState: I18nState): Promise<void> {
	const requestId = ++latestLocaleRequestId;
	const targetLocale = activeState.desiredLocale;
	let nextCatalog: TranslationCatalog | null = null;
	try {
		nextCatalog = await fetchCatalog(targetLocale);
	} catch (error) {
		logger.warn(`Unable to load the ${targetLocale} translation catalog; using English strings.`, error);
	}

	// A newer request may have come in during the fetch.
	if (requestId !== latestLocaleRequestId || targetLocale !== activeState.desiredLocale) {
		return;
	}

	activeState.locale = targetLocale;
	activeState.activeCatalog = nextCatalog ?? {};
	applyDocumentLanguage(nextCatalog ? targetLocale : 'en');
}

/** Keeps <html lang> in step with the shown language, which screen readers use for pronunciation. */
function applyDocumentLanguage(locale: Locale): void {
	if (browser) {
		document.documentElement.lang = locale;
	}
}

export const i18n = {
	get locale(): Locale {
		return getActiveState()?.locale ?? initialLocale;
	},

	get locales(): readonly Locale[] {
		return getSupportedLocales();
	},

	get initialized(): boolean {
		return getActiveState()?.initialized ?? false;
	},

	t(key: string, values?: TranslationValues): string {
		return interpolateTranslation(getActiveState()?.activeCatalog[key] ?? key, values);
	},

	/** Whether the shown language's catalog has key; without it, callers show their English text. */
	hasTranslation(key: string): boolean {
		return key in (getActiveState()?.activeCatalog ?? {});
	},

	async initialize(): Promise<void> {
		const activeState = getActiveState();

		if (!activeState) {
			return;
		}

		if (activeState.initialized) {
			return;
		}

		if (pendingInitialization) {
			return pendingInitialization;
		}

		activeState.initializing = true;

		pendingInitialization = (async () => {
			if (!activeState.hasExplicitSelection) {
				const preferredLocale = getPreferredLocale(readStoredLocale(), readBrowserLocale());
				activeState.desiredLocale = preferredLocale;
				activeState.locale = preferredLocale;
			}

			await syncActiveCatalog(activeState);

			// Only explicit choices are cached; a detected browser language is re-detected each load.
			activeState.initialized = true;
		})().finally(() => {
			activeState.initializing = false;
			pendingInitialization = null;
		});

		return pendingInitialization;
	},

	/**
	 * Applies the signed-in user's saved language, which takes precedence over the browser's.
	 * A null or unsupported value means the user follows the browser language.
	 */
	async applyAccountLocale(locale: string | null | undefined): Promise<void> {
		const activeState = getActiveState();
		if (!activeState) {
			return;
		}

		const chosen = normalizeLocale(locale);
		if (chosen) {
			await this.setLocale(chosen);
			return;
		}

		persistLocale(null);
		activeState.hasExplicitSelection = false;
		const detected = getPreferredLocale(null, readBrowserLocale());
		if (detected === activeState.desiredLocale && activeState.initialized) {
			return;
		}
		activeState.desiredLocale = detected;
		activeState.locale = detected;
		await syncActiveCatalog(activeState);
		activeState.initialized = true;
	},

	async setLocale(locale: Locale): Promise<void> {
		const activeState = getActiveState();

		if (!activeState) {
			return;
		}

		if (locale === activeState.desiredLocale && activeState.initialized) {
			persistLocale(locale);
			return;
		}

		activeState.hasExplicitSelection = true;
		activeState.desiredLocale = locale;
		activeState.locale = locale;

		persistLocale(locale);
		await syncActiveCatalog(activeState);
		activeState.initialized = true;
	}
};