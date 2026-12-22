<script lang="ts">
	import Checkbox from '#lib/components/ui/Checkbox.svelte';
	import Select from '#lib/components/ui/Select.svelte';
	import { updateProfile } from '#lib/api/client.js';
	import type { Profile, UIFont, UITheme } from '#lib/api/types.js';
	import { getValidationAwareErrorMessage } from '#lib/helpers/error.js';
	import { FONTS, THEMES, setUserFont, setUserTheme } from '#lib/appearance.js';
	import { display } from '#lib/display.svelte.js';
	import { useTranslate } from '#lib/i18n/helpers.js';
	import { i18n } from '#lib/i18n/store.svelte.js';

	type Props = {
		profile: Profile;
		onupdated: (profile: Profile) => void;
	};

	let { profile, onupdated }: Props = $props();

	const t = useTranslate(i18n);

	// svelte-ignore state_referenced_locally
	let language = $state(profile.locale ?? '');
	let savingLanguage = $state(false);
	let languageMessage = $state('');
	let languageError = $state('');

	// svelte-ignore state_referenced_locally
	let font = $state<string>(profile.font ?? '');
	let savingFont = $state(false);
	let fontMessage = $state('');
	let fontError = $state('');

	const FONT_LABELS: Record<string, [key: string, fallback: string]> = {
		pixel: ['profile.font.options.pixel', 'Press Start 2P (pixel)'],
		ubuntu: ['profile.font.options.ubuntu', 'Ubuntu'],
		system: ['profile.font.options.system', 'System font']
	};

	async function changeFont(next: string): Promise<void> {
		const previous = font;
		font = next;
		savingFont = true;
		fontMessage = '';
		fontError = '';
		try {
			const updated = await updateProfile({ font: font as UIFont | '' });
			onupdated(updated);
			setUserFont(updated.font);
			fontMessage = t('profile.font.saved', 'Font saved to your account.');
		} catch (caught) {
			font = previous;
			fontError = getValidationAwareErrorMessage(caught, 'profile.font.error', 'Failed to save the font', t);
		} finally {
			savingFont = false;
		}
	}

	// svelte-ignore state_referenced_locally
	let theme = $state<string>(profile.theme ?? '');
	let savingTheme = $state(false);
	let themeMessage = $state('');
	let themeError = $state('');

	const THEME_LABELS: Record<string, [key: string, fallback: string]> = {
		classic: ['profile.theme.options.classic', 'Classic'],
		light: ['profile.theme.options.light', 'Light'],
		phosphor: ['profile.theme.options.phosphor', 'Phosphor'],
		amber: ['profile.theme.options.amber', 'Amber'],
		'ff7-classic': ['profile.theme.options.ff7-classic', 'FF7 Classic'],
		'ff7-mako': ['profile.theme.options.ff7-mako', 'FF7 Mako'],
		'ff7-crimson': ['profile.theme.options.ff7-crimson', 'FF7 Crimson'],
		'ff7-amethyst': ['profile.theme.options.ff7-amethyst', 'FF7 Amethyst'],
		'ff7-midnight': ['profile.theme.options.ff7-midnight', 'FF7 Midnight'],
		'ff7-gold': ['profile.theme.options.ff7-gold', 'FF7 Gold']
	};

	async function changeTheme(next: string): Promise<void> {
		const previous = theme;
		theme = next;
		savingTheme = true;
		themeMessage = '';
		themeError = '';
		try {
			const updated = await updateProfile({ theme: theme as UITheme | '' });
			onupdated(updated);
			setUserTheme(updated.theme);
			themeMessage = t('profile.theme.saved', 'Theme saved to your account.');
		} catch (caught) {
			theme = previous;
			themeError = getValidationAwareErrorMessage(caught, 'profile.theme.error', 'Failed to save the theme', t);
		} finally {
			savingTheme = false;
		}
	}

	// The checkbox starts from the profile as it was when the card opened.
	// svelte-ignore state_referenced_locally
	let coverBadges = $state(profile.cover_badges ?? true);
	let savingBadges = $state(false);
	let badgesMessage = $state('');
	let badgesError = $state('');

	async function changeCoverBadges(next: boolean): Promise<void> {
		const previous = !next;
		coverBadges = next;
		savingBadges = true;
		badgesMessage = '';
		badgesError = '';
		try {
			const updated = await updateProfile({ cover_badges: coverBadges });
			onupdated(updated);
			display.apply(updated);
			badgesMessage = t('profile.coverBadges.saved', 'Saved to your account.');
		} catch (caught) {
			coverBadges = previous;
			badgesError = getValidationAwareErrorMessage(caught, 'profile.coverBadges.error', 'Failed to save the setting', t);
		} finally {
			savingBadges = false;
		}
	}

	/** Language names are shown in their own language, so they are not translated. */
	const LANGUAGE_NAMES: Record<string, string> = { en: 'English', 'pt-BR': 'Português (Brasil)' };

	async function changeLanguage(next: string): Promise<void> {
		const previous = language;
		language = next;
		savingLanguage = true;
		languageMessage = '';
		languageError = '';
		try {
			const updated = await updateProfile({ locale: language });
			onupdated(updated);
			await i18n.applyAccountLocale(updated.locale);
			languageMessage = t('profile.language.saved', 'Language saved to your account.');
		} catch (caught) {
			language = previous;
			languageError = getValidationAwareErrorMessage(caught, 'profile.language.error', 'Failed to save the language', t);
		} finally {
			savingLanguage = false;
		}
	}
</script>

<section class="card stack" aria-labelledby="preferences-card-title">
	<header class="card__header">
		<h2 id="preferences-card-title">{t('profile.preferences.title', 'Preferences')}</h2>
		<p class="card__subtitle">{t('profile.preferences.subtitle', 'How Retroxide looks and reads for you. Each change is saved to your account as you make it, and follows you to other devices.')}</p>
	</header>

	<div class="preferences">
		<div class="preference stack">
			<label class="preference__label" for="profile-language">{t('profile.language.label', 'Language')}</label>
			<Select
				id="profile-language"
				class="preference__select"
				value={language}
				onchange={changeLanguage}
				disabled={savingLanguage}
				aria-describedby="profile-language-hint"
				items={[{ value: '', label: t('profile.language.browser', 'Browser default') }, ...i18n.locales.map((locale) => ({ value: locale, label: LANGUAGE_NAMES[locale] ?? locale }))]}
			/>
			<p class="preference__hint" id="profile-language-hint">
				{t('profile.language.hint', 'Saved to your account and used on every device, regardless of the browser language.')}
			</p>
			{#if languageError}
				<p class="message message--error" role="alert">{languageError}</p>
			{:else if languageMessage}
				<p class="message" role="status">{languageMessage}</p>
			{/if}
		</div>

		<div class="preference stack">
			<label class="preference__label" for="profile-font">{t('profile.font.label', 'Font')}</label>
			<Select
				id="profile-font"
				class="preference__select"
				value={font}
				onchange={changeFont}
				disabled={savingFont}
				aria-describedby="profile-font-hint"
				items={[{ value: '', label: t('profile.font.default', 'Application default') }, ...FONTS.map((option) => ({ value: option, label: t(...FONT_LABELS[option]) }))]}
			/>
			<p class="preference__hint" id="profile-font-hint">
				{t('profile.font.hint', 'Your own font, used everywhere you sign in. The application default is set by an administrator.')}
			</p>
			{#if fontError}
				<p class="message message--error" role="alert">{fontError}</p>
			{:else if fontMessage}
				<p class="message" role="status">{fontMessage}</p>
			{/if}
		</div>

		<div class="preference stack">
			<label class="preference__label" for="profile-theme">{t('profile.theme.label', 'Theme')}</label>
			<Select
				id="profile-theme"
				class="preference__select"
				value={theme}
				onchange={changeTheme}
				disabled={savingTheme}
				aria-describedby="profile-theme-hint"
				items={[{ value: '', label: t('profile.theme.default', 'Application default') }, ...THEMES.map((option) => ({ value: option, label: t(...THEME_LABELS[option]) }))]}
			/>
			<p class="preference__hint" id="profile-theme-hint">
				{t('profile.theme.hint', 'Your own colour theme, used everywhere you sign in. The application default is set by an administrator.')}
			</p>
			{#if themeError}
				<p class="message message--error" role="alert">{themeError}</p>
			{:else if themeMessage}
				<p class="message" role="status">{themeMessage}</p>
			{/if}
		</div>

		<div class="preference stack">
			<label class="cover-badges">
				<Checkbox checked={coverBadges} onchange={changeCoverBadges} disabled={savingBadges} aria-describedby="profile-cover-badges-hint" />
				<span class="preference__label">{t('profile.coverBadges.label', 'Verification badges on covers')}</span>
			</label>
			<p class="preference__hint" id="profile-cover-badges-hint">
				{t('profile.coverBadges.hint', 'A mark in the corner of each library cover: ✓ verified against its DAT, ! partly matching, ? not in the DAT.')}
			</p>
			{#if badgesError}
				<p class="message message--error" role="alert">{badgesError}</p>
			{:else if badgesMessage}
				<p class="message" role="status">{badgesMessage}</p>
			{/if}
		</div>
	</div>
</section>

<style>
	.card {
		--layout-gap: 1.5rem;
		min-width: 0;
		padding: 1.5rem;
		border: 2px solid var(--pixel-window-border, var(--pixel-border));
		border-radius: 0.35rem;
		background: var(--pixel-window, var(--pixel-panel));
		box-shadow: var(--pixel-window-frame, none);
	}

	.card__header {
		display: grid;
		gap: 0.6rem;
	}

	h2 {
		margin: 0;
		font-size: 0.85rem;
	}

	.card__subtitle {
		margin: 0;
		font-size: 0.5rem;
		line-height: 1.7;
		color: var(--pixel-muted);
	}

	/* Two columns where there is room: language beside font, theme beside the cover marks. */
	.preferences {
		display: grid;
		grid-template-columns: repeat(auto-fit, minmax(min(100%, 17rem), 1fr));
		align-items: start;
		gap: 1.5rem 2rem;
	}

	.preference {
		--layout-gap: 0.5rem;
		min-width: 0;
	}

	.preference__label {
		font-size: 0.55rem;
		color: var(--pixel-text);
	}

	.preference :global(.preference__select) {
		width: 100%;
		min-width: 0;
		min-height: 2.4rem;
		padding: 0.5rem 0.75rem;
		border: 0;
		border-radius: 0.5rem;
		background: var(--pixel-field);
		color: var(--pixel-text);
		font: inherit;
		font-size: 0.6rem;
	}

	.preference :global(.preference__select:focus-visible) {
		outline: 2px solid var(--pixel-focus);
		outline-offset: 2px;
	}

	.preference__hint {
		margin: 0;
		font-size: 0.45rem;
		line-height: 1.7;
		color: var(--pixel-muted);
	}

	.cover-badges {
		display: flex;
		align-items: center;
		gap: 0.6rem;
		min-height: 2.4rem;
		cursor: pointer;
	}

	.message {
		margin: 0;
		font-size: 0.5rem;
		line-height: 1.6;
		color: var(--pixel-muted);
	}

	.message--error {
		color: var(--pixel-danger-text);
	}
</style>
