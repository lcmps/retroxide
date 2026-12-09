import { browser } from '$app/env';
import { hasStoredSession } from '#lib/api/client.js';
import type { Appearance, UIFont, UITheme } from '#lib/api/types.js';

export const FONTS: readonly UIFont[] = ['pixel', 'ubuntu', 'system'];
export const THEMES: readonly UITheme[] = [
	'classic',
	'light',
	'phosphor',
	'amber',
	'ff7-classic',
	'ff7-mako',
	'ff7-crimson',
	'ff7-amethyst',
	'ff7-midnight',
	'ff7-gold'
];

/** The font files to wait for before painting; the system font has none. */
const FONT_FAMILIES: Partial<Record<UIFont, string>> = {
	pixel: 'Press Start 2P',
	ubuntu: 'Ubuntu'
};

/**
 * One presentation choice shown as a data attribute on <html>: the application default (an admin
 * setting) or the signed-in user's own choice. The value shown is cached so the next page load
 * starts with it before the server answers; static/appearance-boot.js reads the same cache.
 */
class Preference<T extends string> {
	#default: T | null = null;
	#user: T | null = null;
	/** Whether the signed-in user's choice has been learned; until then the default may be wrong. */
	#userKnown = false;

	readonly values: readonly T[];
	readonly fallback: T;
	readonly attribute: 'font' | 'theme';
	readonly storageKey: string;

	constructor(values: readonly T[], fallback: T, attribute: 'font' | 'theme', storageKey: string) {
		this.values = values;
		this.fallback = fallback;
		this.attribute = attribute;
		this.storageKey = storageKey;
	}

	#parse(value: unknown): T | null {
		return typeof value === 'string' && (this.values as readonly string[]).includes(value) ? (value as T) : null;
	}

	#cached(): T | null {
		try {
			return this.#parse(localStorage.getItem(this.storageKey));
		} catch {
			return null;
		}
	}

	#render(value: T): void {
		// The fallback is the stylesheet's :root, so it needs no attribute.
		if (value === this.fallback) {
			delete document.documentElement.dataset[this.attribute];
		} else {
			document.documentElement.dataset[this.attribute] = value;
		}
	}

	/** Shows the user's own choice when they made one, else the application default. */
	apply(): void {
		if (!browser) return;
		// The default answers before the profile does; showing it in between would flash the wrong
		// choice for every user with their own.
		const awaitingUser = !this.#userKnown && hasStoredSession();
		const value = awaitingUser ? null : (this.#user ?? this.#default);
		if (!value) {
			this.#render(this.#cached() ?? this.fallback);
			return;
		}
		this.#render(value);
		try {
			localStorage.setItem(this.storageKey, value);
		} catch {
			// Storage can be unavailable; the choice still applies for this page.
		}
	}

	setDefault(value: unknown): void {
		this.#default = this.#parse(value);
		this.apply();
	}

	setUser(value: unknown): void {
		this.#user = this.#parse(value);
		this.#userKnown = true;
		this.apply();
	}

	shown(): T {
		return this.#parse(document.documentElement.dataset[this.attribute]) ?? this.fallback;
	}
}

const font = new Preference<UIFont>(FONTS, 'pixel', 'font', 'retroxide.font');
const theme = new Preference<UITheme>(THEMES, 'classic', 'theme', 'retroxide.theme');

/** Starts in the last font and theme this browser showed, until the server's settings arrive. */
export function applyCachedAppearance(): void {
	font.apply();
	theme.apply();
}

/** Sets the application defaults, which apply to users without their own choice. */
export function setDefaultAppearance(appearance: Partial<Appearance> | null | undefined): void {
	font.setDefault(appearance?.font);
	theme.setDefault(appearance?.theme);
}

/** Sets the application default font, which applies to users without their own choice. */
export function setDefaultFont(value: string | null | undefined): void {
	font.setDefault(value);
}

/** Sets the application default theme, which applies to users without their own choice. */
export function setDefaultTheme(value: string | null | undefined): void {
	theme.setDefault(value);
}

/** Sets the signed-in user's font; null falls back to the application default. */
export function setUserFont(value: string | null | undefined): void {
	font.setUser(value);
}

/** Sets the signed-in user's theme; null falls back to the application default. */
export function setUserTheme(value: string | null | undefined): void {
	theme.setUser(value);
}

/** Sets the signed-in user's choices, or clears them all with null (on signing out). */
export function setUserAppearance(profile: { font?: string | null; theme?: string | null } | null): void {
	font.setUser(profile?.font);
	theme.setUser(profile?.theme);
}

/** Resolves once the shown font's file has loaded, so text is first painted at its final size. */
export async function loadShownFont(): Promise<void> {
	const family = FONT_FAMILIES[font.shown()];
	if (family) {
		await document.fonts.load(`1em "${family}"`);
	}
}
