<script lang="ts">
	import type { FileVerification, RomVerification } from '#lib/api/types.js';
	import { badgeLabel, flagLabel, statusHint } from '#lib/dat/labels.js';
	import { useTranslate } from '#lib/i18n/helpers.js';
	import { i18n } from '#lib/i18n/store.svelte.js';

	type Props = {
		verification: FileVerification | RomVerification;
		/** Leaves out the flags, for tight spaces. */
		compact?: boolean;
	};

	let { verification, compact = false }: Props = $props();

	const t = useTranslate(i18n);
	const tone = $derived(
		verification.status === 'verified'
			? verification.flags.includes('bad')
				? 'warning'
				: 'good'
			: verification.status === 'mismatch'
				? 'warning'
				: 'muted'
	);
	const icon = $derived(tone === 'good' ? '✓' : tone === 'warning' ? '!' : '?');
	const hint = $derived(statusHint(verification, t));
</script>

<span class="verification">
	<span class={`badge badge--${tone}`} title={hint}>
		<span class="badge__icon" aria-hidden="true">{icon}</span>
		{badgeLabel(verification, t)}
		<span class="visually-hidden">: {hint}</span>
	</span>
	{#if !compact}
		{#each verification.flags as flag (flag)}
			<span class={['flag', { 'flag--bad': flag === 'bad' }]}>{flagLabel(flag, t)}</span>
		{/each}
	{/if}
</span>

<style>
	.verification {
		display: inline-flex;
		flex-wrap: wrap;
		align-items: center;
		gap: 0.35rem;
	}

	.badge,
	.flag {
		display: inline-flex;
		align-items: center;
		gap: 0.35rem;
		padding: 0.3rem 0.5rem 0.25rem;
		border-radius: 0.3rem;
		font-size: 0.5rem;
		line-height: 1.2;
		white-space: nowrap;
	}

	.badge {
		border: 2px solid currentColor;
	}

	.badge--good {
		color: var(--pixel-accent-strong);
	}

	.badge--warning {
		color: var(--pixel-danger-text);
	}

	.badge--muted {
		color: var(--pixel-muted);
	}

	.badge__icon {
		font-weight: bold;
	}

	.flag {
		border: 1px solid var(--pixel-border);
		color: var(--pixel-text);
	}

	.flag--bad {
		color: var(--pixel-danger-text);
	}

	.visually-hidden {
		position: absolute;
		width: 1px;
		height: 1px;
		overflow: hidden;
		clip: rect(0, 0, 0, 0);
		white-space: nowrap;
	}
</style>
