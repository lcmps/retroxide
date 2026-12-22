<script lang="ts">
	import { resolve } from '$app/paths';
	import type { AuditEvent } from '#lib/api/types.js';
	import { actionLabel } from '#lib/audit/labels.js';
	import { useTranslate } from '#lib/i18n/helpers.js';
	import { i18n } from '#lib/i18n/store.svelte.js';

	type Props = {
		events: AuditEvent[];
		/** IDs of ROMs and accounts that still exist link to them; anything else shows its recorded name. */
		existingUsers?: ReadonlySet<string>;
	};

	let { events, existingUsers = new Set() }: Props = $props();

	const t = useTranslate(i18n);

	let expanded = $state<Record<number, boolean>>({});

	const timeFormat = $derived(new Intl.DateTimeFormat(i18n.locale, { dateStyle: 'medium', timeStyle: 'medium' }));

	function actorLabel(event: AuditEvent): string {
		switch (event.actor_kind) {
			case 'system':
				return t('audit.actor.system', 'Retroxide');
			case 'anonymous':
				return t('audit.actor.anonymous', 'Not signed in');
			case 'client':
				return t('audit.actor.client', '{name} (API client)', { name: event.actor_name || event.actor_id || '' });
			default:
				return event.actor_name || event.actor_id || '';
		}
	}

	/** IDs longer than this, such as stored files' content addresses, are shortened. */
	const SHORT_ID = 16;

	function targetLabel(event: AuditEvent): string {
		if (event.target_name) return event.target_name;
		const id = event.target_id ?? '';
		return id.length > SHORT_ID ? `${id.slice(0, SHORT_ID)}…` : id;
	}

	/** ROMs the loaded events show as deleted, so earlier events about them do not link to them. */
	const deletedROMs = $derived(new Set(events.filter((event) => event.action === 'rom.deleted').map((event) => event.target_id)));

	/** Where a target can be opened, when it is a ROM or an account that still exists. */
	function targetHref(event: AuditEvent): string | null {
		if (!event.target_id) return null;
		if (event.target_type === 'rom' && !deletedROMs.has(event.target_id)) return resolve('/rom/[rom_id]', { rom_id: event.target_id });
		if (event.target_type === 'user' && existingUsers.has(event.target_id)) return resolve('/users');
		return null;
	}

	function detailValue(value: unknown): string {
		if (Array.isArray(value)) return value.join(', ');
		if (value !== null && typeof value === 'object') return JSON.stringify(value);
		return String(value);
	}

	function toggle(id: number): void {
		expanded = { ...expanded, [id]: !expanded[id] };
	}
</script>

<div class="audit-table-wrap">
	<table class="audit-table">
		<thead>
			<tr>
				<th scope="col">{t('audit.columns.time', 'Time')}</th>
				<th scope="col">{t('audit.columns.actor', 'Who')}</th>
				<th scope="col">{t('audit.columns.action', 'Action')}</th>
				<th scope="col">{t('audit.columns.target', 'Target')}</th>
				<th scope="col">{t('audit.columns.ip', 'IP address')}</th>
				<th scope="col"><span class="visually-hidden">{t('audit.columns.details', 'Details')}</span></th>
			</tr>
		</thead>
		<tbody>
			{#each events as event (event.id)}
				{const href = $derived(targetHref(event))}
				{const hasDetails = $derived(Boolean(event.details && Object.keys(event.details).length > 0) || Boolean(event.request_id))}
				<tr class={{ 'audit-row--failed': event.action === 'auth.login_failed' }}>
					<td><time datetime={event.at} title={event.at}>{timeFormat.format(new Date(event.at))}</time></td>
					<td>{actorLabel(event)}</td>
					<td class="audit-action">{actionLabel(event.action, t)}</td>
					<td class="audit-target" title={event.target_id}>
						{#if href}
							<a {href}>{targetLabel(event)}</a>
						{:else}
							{targetLabel(event)}
						{/if}
					</td>
					<td class="audit-ip">{event.ip ?? ''}</td>
					<td>
						{#if hasDetails}
							<button
								type="button"
								class="audit-toggle"
								aria-expanded={expanded[event.id] ?? false}
								aria-controls={`audit-details-${event.id}`}
								onclick={() => toggle(event.id)}
							>
								{expanded[event.id] ? t('audit.hideDetails', 'Hide') : t('audit.showDetails', 'Details')}
							</button>
						{/if}
					</td>
				</tr>
				{#if hasDetails && expanded[event.id]}
					<tr class="audit-details-row" id={`audit-details-${event.id}`}>
						<td colspan="6">
							<dl class="audit-details">
								{#each Object.entries(event.details ?? {}) as [key, value] (key)}
									<dt>{key}</dt>
									<dd>{detailValue(value)}</dd>
								{/each}
								{#if event.request_id}
									<dt>{t('audit.requestId', 'Request ID')}</dt>
									<dd>{event.request_id}</dd>
								{/if}
							</dl>
						</td>
					</tr>
				{/if}
			{/each}
		</tbody>
	</table>
</div>

<style>
	.audit-table-wrap {
		overflow-x: auto;
		border: 2px solid var(--pixel-window-border, var(--pixel-border));
		background: var(--pixel-window, var(--pixel-panel));
		box-shadow: var(--pixel-window-frame, none);
	}

	.audit-table {
		width: 100%;
		border-collapse: collapse;
		font-size: 0.55rem;
	}

	th,
	td {
		padding: 0.6rem 0.75rem;
		text-align: left;
		vertical-align: top;
		border-bottom: 1px solid var(--pixel-divider-subtle, var(--pixel-border));
	}

	th {
		font-size: 0.5rem;
		letter-spacing: 0.08em;
		text-transform: uppercase;
		color: var(--pixel-muted);
		white-space: nowrap;
	}

	td a {
		text-decoration: underline;
	}

	.audit-ip,
	.audit-action,
	time {
		white-space: nowrap;
	}

	.audit-target {
		overflow-wrap: anywhere;
	}

	.audit-row--failed td:nth-child(3) {
		color: var(--pixel-danger-text);
	}

	.audit-toggle {
		min-height: 0;
		padding: 0.3rem 0.5rem;
		font-size: 0.5rem;
		cursor: pointer;
	}

	.audit-details {
		display: grid;
		grid-template-columns: max-content 1fr;
		gap: 0.35rem 1rem;
		margin: 0;
	}

	.audit-details dt {
		color: var(--pixel-muted);
	}

	.audit-details dd {
		margin: 0;
		overflow-wrap: anywhere;
	}

	.visually-hidden {
		position: absolute;
		width: 1px;
		height: 1px;
		overflow: hidden;
		clip-path: inset(50%);
	}
</style>
