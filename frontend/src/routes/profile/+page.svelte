<script lang="ts">
	import { onMount } from 'svelte';
	import { page } from '$app/state';
	import { resolve } from '$app/paths';
	import AccountCard from '#lib/components/profile/AccountCard.svelte';
	import PreferencesCard from '#lib/components/profile/PreferencesCard.svelte';
	import SettingsCard from '#lib/components/profile/SettingsCard.svelte';
	import NotificationsCard from '#lib/components/notifications/NotificationsCard.svelte';
	import StorageCard from '#lib/components/storage/StorageCard.svelte';
	import { getProfile, getSettings } from '#lib/api/client.js';
	import type { Profile, SettingsResponse } from '#lib/api/types.js';
	import { getErrorMessage } from '#lib/helpers/error.js';
	import { useTranslate } from '#lib/i18n/helpers.js';
	import { i18n } from '#lib/i18n/store.svelte.js';
	import { sectionFor, sectionsFor, type SectionId } from '#lib/profile/sections.js';

	const t = useTranslate(i18n);

	let profile = $state<Profile | null>(null);
	let settings = $state<SettingsResponse | null>(null);
	let loading = $state(true);
	let error = $state('');

	/** The sections this account may open, grouped as the menu shows them. */
	const groups = $derived(sectionsFor(profile?.role));
	/** The section named in the address, or the first one. */
	const current = $derived(sectionFor(page.url.searchParams.get('section'), profile?.role));

	const GROUP_LABELS: Record<string, [key: string, fallback: string]> = {
		personal: ['profile.sections.personal', 'You'],
		server: ['profile.sections.server', 'Server']
	};
	const SECTION_LABELS: Record<SectionId, [key: string, fallback: string]> = {
		account: ['profile.sections.account', 'Account'],
		preferences: ['profile.sections.preferences', 'Preferences'],
		settings: ['profile.sections.settings', 'Settings'],
		storage: ['profile.sections.storage', 'Storage'],
		notifications: ['profile.sections.notifications', 'Notifications']
	};

	onMount(() => {
		void i18n.initialize();
		void Promise.all([getProfile(), getSettings()])
			.then(([loadedProfile, loadedSettings]) => {
				profile = loadedProfile;
				settings = loadedSettings;
			})
			.catch((caught: unknown) => {
				error = getErrorMessage(caught, 'profile.errors.load', 'Failed to load your profile', t);
			})
			.finally(() => {
				loading = false;
			});
	});
</script>

<svelte:head>
	<title>{t(...SECTION_LABELS[current])} · {t('profile.heading', 'Profile & settings')} · Retroxide</title>
</svelte:head>

<section class="page-shell" aria-labelledby="profile-title">
	<div class="page-layout stack">
		<h1 id="profile-title" class="page-title">{t('profile.heading', 'Profile & settings')}</h1>

		{#if loading}
			<p class="page-state">{t('profile.loading', 'Loading...')}</p>
		{:else if error}
			<p class="page-state page-state--error" role="alert">{error}</p>
		{:else if profile && settings}
			<div class="settings-layout">
				<nav class="settings-nav" aria-label={t('profile.sections.label', 'Sections')}>
					{#each groups as group (group.id)}
						<div class="settings-nav__group">
							<p class="settings-nav__heading" id={`settings-nav-${group.id}`}>{t(...GROUP_LABELS[group.id])}</p>
							<ul aria-labelledby={`settings-nav-${group.id}`}>
								{#each group.sections as section (section)}
									<li>
										<a
											href={`${resolve('/profile')}?section=${section}`}
											aria-current={section === current ? 'page' : undefined}
											data-sveltekit-noscroll
										>
											{t(...SECTION_LABELS[section])}
										</a>
									</li>
								{/each}
							</ul>
						</div>
					{/each}
				</nav>

				<div class="settings-panel">
					{#if current === 'account'}
						<AccountCard {profile} onupdated={(updated) => (profile = updated)} />
					{:else if current === 'preferences'}
						<PreferencesCard {profile} onupdated={(updated) => (profile = updated)} />
					{:else if current === 'settings'}
						<SettingsCard {settings} onupdated={(updated) => (settings = updated)} />
					{:else if current === 'storage'}
						<StorageCard />
					{:else if current === 'notifications'}
						<NotificationsCard />
					{/if}
				</div>
			</div>
		{/if}
	</div>
</section>

<style>
	/* A menu of sections beside the one that is open. */
	.settings-layout {
		display: grid;
		grid-template-columns: 12rem minmax(0, 1fr);
		align-items: start;
		gap: 2rem;
		margin-top: 1rem;
	}

	.settings-nav {
		position: sticky;
		top: 1rem;
		display: grid;
		gap: 1.5rem;
	}

	.settings-nav__group {
		display: grid;
		gap: 0.6rem;
	}

	.settings-nav__heading {
		margin: 0;
		padding-inline: 0.75rem;
		font-size: 0.45rem;
		letter-spacing: 0.08em;
		text-transform: uppercase;
		color: var(--pixel-muted);
	}

	.settings-nav ul {
		display: grid;
		gap: 0.25rem;
		margin: 0;
		padding: 0;
		list-style: none;
	}

	.settings-nav a {
		display: block;
		padding: 0.65rem 0.75rem;
		border: 2px solid transparent;
		border-radius: 0.4rem;
		color: var(--pixel-text);
		font-size: 0.55rem;
		text-decoration: none;
	}

	.settings-nav a:hover {
		border-color: var(--pixel-border-strong);
	}

	.settings-nav a:focus-visible {
		outline: 2px solid var(--pixel-focus);
		outline-offset: 2px;
	}

	.settings-nav a[aria-current] {
		border-color: var(--pixel-accent);
		background: var(--pixel-accent);
		color: var(--pixel-on-accent);
	}

	/* Long enough to read comfortably, never as wide as the whole page. */
	.settings-panel {
		min-width: 0;
		max-width: 56rem;
	}

	/* Narrow screens: the menu becomes a row of tabs above the section. */
	@media (max-width: 60rem) {
		.settings-layout {
			grid-template-columns: minmax(0, 1fr);
			gap: 1.25rem;
		}

		.settings-nav {
			position: static;
			display: flex;
			flex-wrap: wrap;
			gap: 0.5rem 1.25rem;
		}

		.settings-nav__group {
			display: flex;
			flex-wrap: wrap;
			align-items: center;
			gap: 0.4rem;
		}

		.settings-nav__heading {
			padding-inline: 0 0.25rem;
		}

		.settings-nav ul {
			display: flex;
			flex-wrap: wrap;
			gap: 0.4rem;
		}

		.settings-nav a {
			padding: 0.5rem 0.7rem;
			border-color: var(--pixel-border-strong);
			font-size: 0.5rem;
		}
	}

	@media (max-width: 640px) {
		.page-state {
			text-align: center;
		}
	}
</style>
