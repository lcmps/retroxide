export type Locale = 'en' | 'pt-BR';

export type TranslationCatalog = Record<string, string>;

export type TranslationValues = Record<string, string | number>;

const SUPPORTED_LOCALES: readonly Locale[] = ['en', 'pt-BR'];

const INTERPOLATION_PATTERN = /\{([^{}]+)\}/g;

function isLocale(value: string | null | undefined): value is Locale {
	return value === 'en' || value === 'pt-BR';
}

/**
 * Get list of supported locales.
 *
 * @returns Array of supported locale strings
 */
export function getSupportedLocales(): readonly Locale[] {
	return SUPPORTED_LOCALES;
}

/**
 * Normalize a language tag to a supported locale.
 * Handles various formats like 'en-US', 'pt', 'pt-br', etc.
 *
 * @param value - Language tag to normalize
 * @returns Normalized locale or null if not supported
 */
export function normalizeLocale(value: string | null | undefined): Locale | null {
	if (!value) {
		return null;
	}

	if (isLocale(value)) {
		return value;
	}

	const lowerCasedValue = value.toLowerCase();
	if (lowerCasedValue === 'en' || lowerCasedValue.startsWith('en-')) {
		return 'en';
	}

	if (lowerCasedValue === 'pt-br' || lowerCasedValue === 'pt' || lowerCasedValue.startsWith('pt-')) {
		return 'pt-BR';
	}

	return null;
}

/**
 * Determine the preferred locale based on user preference and browser settings.
 * Priority: stored locale > normalized browser locale > English (default)
 *
 * @param storedLocale - User-selected locale from localStorage
 * @param browserLocale - Browser's language from navigator.language
 * @returns The preferred locale
 */
export function getPreferredLocale(
	storedLocale: string | null | undefined,
	browserLocale: string | null | undefined
): Locale {
	return normalizeLocale(storedLocale) ?? normalizeLocale(browserLocale) ?? 'en';
}

/**
 * Parse and validate a translation catalog from untrusted data (e.g., API response).
 * Ensures all keys and values are strings.
 *
 * @param value - Raw data to parse
 * @returns Validated translation catalog
 * @throws Error if payload is invalid
 */
export function parseTranslationCatalog(value: unknown): TranslationCatalog {
	if (!value || typeof value !== 'object' || Array.isArray(value)) {
		throw new Error('Invalid translation catalog payload');
	}

	const catalog: TranslationCatalog = {};

	for (const [key, entry] of Object.entries(value)) {
		if (typeof entry !== 'string') {
			throw new Error(`Invalid translation value for key \"${key}\"`);
		}

		catalog[key] = entry;
	}

	return catalog;
}

/**
 * Replace interpolation placeholders in a translation string.
 * Placeholders use {key} syntax. Unknown keys are left unchanged.
 *
 * @param template - Template string with {key} placeholders
 * @param values - Object with interpolation values
 * @returns Interpolated string
 */
export function interpolateTranslation(template: string, values?: TranslationValues): string {
	if (!values) {
		return template;
	}

	return template.replace(INTERPOLATION_PATTERN, (match, key: string) => {
		const value = values[key.trim()];
		return value === undefined ? match : String(value);
	});
}
