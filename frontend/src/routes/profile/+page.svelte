<script lang="ts">
	import { onMount } from 'svelte';
	import ProfileCard from '#lib/components/profile/ProfileCard.svelte';
	import SettingsCard from '#lib/components/profile/SettingsCard.svelte';
	import NotificationsCard from '#lib/components/notifications/NotificationsCard.svelte';
	import StorageCard from '#lib/components/storage/StorageCard.svelte';
	import { getProfile, getSettings } from '#lib/api/client.js';
	import type { Profile, SettingsResponse } from '#lib/api/types.js';
	import { getErrorMessage } from '#lib/helpers/error.js';
	import { useTranslate } from '#lib/i18n/helpers.js';
	import { i18n } from '#lib/i18n/store.svelte.js';

	const t = useTranslate(i18n);

	let profile = $state<Profile | null>(null);
	let settings = $state<SettingsResponse | null>(null);
	let loading = $state(true);
	let error = $state('');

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
	<title>{t('profile.heading', 'Profile & settings')} · Retroxide</title>
</svelte:head>

<section class="page-shell" aria-labelledby="profile-title">
	<div class="page-layout profile-layout stack">
		<h1 id="profile-title" class="page-title">{t('profile.heading', 'Profile & settings')}</h1>

		{#if loading}
			<p class="page-state">{t('profile.loading', 'Loading...')}</p>
		{:else if error}
			<p class="page-state page-state--error" role="alert">{error}</p>
		{:else if profile && settings}
			<div class="profile-grid">
				<ProfileCard {profile} onupdated={(updated) => (profile = updated)} />
				<SettingsCard {settings} onupdated={(updated) => (settings = updated)} />
			</div>
			{#if profile.role === 'admin'}
				<div class="profile-wide">
					<StorageCard />
				</div>
				<div class="profile-wide">
					<NotificationsCard />
				</div>
			{/if}
		{/if}
	</div>
</section>

<style>
	/* Side by side on wide screens; stacked once the cards would get cramped. */
	.profile-grid {
		display: grid;
		grid-template-columns: minmax(0, 2fr) minmax(0, 3fr);
		align-items: start;
		gap: 1.5rem;
	}

	/* Notifications sit under both cards, as wide as the two together. */
	.profile-wide {
		min-width: 0;
	}

	@media (max-width: 60rem) {
		.profile-layout {
			max-width: 40rem;
		}

		.profile-grid {
			grid-template-columns: minmax(0, 1fr);
		}
	}

	@media (max-width: 640px) {
		.page-state {
			text-align: center;
		}
	}
</style>
