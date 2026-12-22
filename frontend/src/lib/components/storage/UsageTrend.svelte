<script lang="ts">
	import type { StorageHistoryPoint } from '#lib/api/types.js';
	import { formatBytes } from '#lib/helpers/format.js';
	import { useTranslate } from '#lib/i18n/helpers.js';
	import { i18n } from '#lib/i18n/store.svelte.js';
	import { trend } from '#lib/storage/storage.js';

	let { points }: { points: StorageHistoryPoint[] } = $props();

	const t = useTranslate(i18n);
	const HEIGHT = 160;
	const PAD = { top: 10, right: 8, bottom: 20, left: 8 };

	let width = $state(600);
	let hovered = $state<number | null>(null);

	const days = $derived(trend(points));
	const top = $derived(Math.max(1, ...days.map((day) => day.total)));
	const plotWidth = $derived(Math.max(1, width - PAD.left - PAD.right));
	const plotHeight = HEIGHT - PAD.top - PAD.bottom;

	function x(index: number): number {
		return PAD.left + (days.length < 2 ? plotWidth / 2 : (index / (days.length - 1)) * plotWidth);
	}

	function y(bytes: number): number {
		return PAD.top + plotHeight - (bytes / top) * plotHeight;
	}

	function line(values: number[]): string {
		return values.map((value, index) => `${index === 0 ? 'M' : 'L'}${x(index).toFixed(1)},${y(value).toFixed(1)}`).join(' ');
	}

	function formatDay(day: string): string {
		const date = new Date(`${day}T00:00:00Z`);
		return Number.isNaN(date.getTime()) ? day : date.toLocaleDateString(i18n.locale, { month: 'short', day: 'numeric', timeZone: 'UTC' });
	}

	function hover(event: PointerEvent): void {
		const box = (event.currentTarget as SVGSVGElement).getBoundingClientRect();
		const offset = event.clientX - box.left - PAD.left;
		hovered = days.length < 2 ? 0 : Math.min(days.length - 1, Math.max(0, Math.round((offset / plotWidth) * (days.length - 1))));
	}

	const point = $derived(hovered === null ? null : days[hovered]);
</script>

<section class="trend stack" aria-labelledby="storage-trend-title">
	<h3 id="storage-trend-title">{t('storage.trend.title', 'Space over the last 90 days')}</h3>
	{#if days.length < 2}
		<p class="message">{t('storage.trend.empty', 'The trend appears once the server has measured its storage on two days.')}</p>
	{:else}
		<ul class="legend">
			<li><span class="key key--used" aria-hidden="true"></span>{t('storage.trend.used', 'Used')}</li>
			<li><span class="key key--total" aria-hidden="true"></span>{t('storage.trend.total', 'Total size')}</li>
		</ul>
		<div class="plot" bind:clientWidth={width}>
			<svg
				width={width}
				height={HEIGHT}
				role="img"
				aria-label={t('storage.trend.summary', 'Used space went from {from} to {to}.', {
					from: formatBytes(days[0].used, i18n.locale),
					to: formatBytes(days[days.length - 1].used, i18n.locale)
				})}
				onpointermove={hover}
				onpointerleave={() => (hovered = null)}
			>
				<line class="baseline" x1={PAD.left} x2={PAD.left + plotWidth} y1={y(0)} y2={y(0)} />
				<path class="series series--total" d={line(days.map((day) => day.total))} />
				<path class="series series--used" d={line(days.map((day) => day.used))} />
				<text class="tick" x={PAD.left} y={HEIGHT - 4}>{formatDay(days[0].day)}</text>
				<text class="tick" x={PAD.left + plotWidth} y={HEIGHT - 4} text-anchor="end">{formatDay(days[days.length - 1].day)}</text>
				{#if point && hovered !== null}
					<line class="crosshair" x1={x(hovered)} x2={x(hovered)} y1={PAD.top} y2={y(0)} />
					<circle class="dot dot--total" cx={x(hovered)} cy={y(point.total)} r="4" />
					<circle class="dot dot--used" cx={x(hovered)} cy={y(point.used)} r="4" />
				{/if}
			</svg>
			{#if point && hovered !== null}
				<div style:left={`${x(hovered)}px`} class={['tooltip', { 'tooltip--left': x(hovered) > width / 2 }]} role="status">
					<strong>{formatDay(point.day)}</strong>
					<span>{t('storage.trend.used', 'Used')}: {formatBytes(point.used, i18n.locale)}</span>
					<span>{t('storage.trend.total', 'Total size')}: {formatBytes(point.total, i18n.locale)}</span>
				</div>
			{/if}
		</div>
		<table class="visually-hidden">
			<caption>{t('storage.trend.title', 'Space over the last 90 days')}</caption>
			<thead>
				<tr>
					<th scope="col">{t('storage.trend.day', 'Day')}</th>
					<th scope="col">{t('storage.trend.used', 'Used')}</th>
					<th scope="col">{t('storage.trend.total', 'Total size')}</th>
				</tr>
			</thead>
			<tbody>
				{#each days as day (day.day)}
					<tr>
						<th scope="row">{formatDay(day.day)}</th>
						<td>{formatBytes(day.used, i18n.locale)}</td>
						<td>{formatBytes(day.total, i18n.locale)}</td>
					</tr>
				{/each}
			</tbody>
		</table>
	{/if}
</section>

<style>
	.trend {
		--layout-gap: 0.75rem;
	}

	h3 {
		margin: 0;
		font-size: 0.65rem;
	}

	.message {
		margin: 0;
		font-size: 0.5rem;
		line-height: 1.7;
		color: var(--pixel-muted);
	}

	.legend {
		display: flex;
		gap: 1rem;
		margin: 0;
		padding: 0;
		list-style: none;
		font-size: 0.45rem;
		color: var(--pixel-muted);
	}

	.legend li {
		display: flex;
		align-items: center;
		gap: 0.35rem;
	}

	.key {
		width: 1rem;
		height: 0;
		border-top: 2px solid var(--storage-rom, #338ced);
	}

	.key--total {
		border-top: 2px dashed var(--pixel-muted);
	}

	.plot {
		position: relative;
		min-width: 0;
	}

	svg {
		display: block;
		touch-action: pan-y;
	}

	.baseline {
		stroke: var(--pixel-divider);
		stroke-width: 1;
	}

	.series {
		fill: none;
		stroke-width: 2;
		stroke-linejoin: round;
		stroke-linecap: round;
	}

	.series--used {
		stroke: var(--storage-rom, #338ced);
	}

	.series--total {
		stroke: var(--pixel-muted);
		stroke-dasharray: 4 4;
	}

	.tick {
		font-size: 9px;
		fill: var(--pixel-muted);
	}

	.crosshair {
		stroke: var(--pixel-muted);
		stroke-width: 1;
	}

	.dot {
		stroke: var(--pixel-window, var(--pixel-panel));
		stroke-width: 2;
	}

	.dot--used {
		fill: var(--storage-rom, #338ced);
	}

	.dot--total {
		fill: var(--pixel-muted);
	}

	.tooltip {
		position: absolute;
		top: 0;
		display: grid;
		gap: 0.2rem;
		margin-left: 0.6rem;
		padding: 0.45rem 0.6rem;
		border: 2px solid var(--pixel-border);
		border-radius: 0.3rem;
		background: var(--pixel-panel-strong, var(--pixel-panel));
		font-size: 0.45rem;
		white-space: nowrap;
		pointer-events: none;
	}

	.tooltip--left {
		transform: translateX(calc(-100% - 1.2rem));
	}

	.visually-hidden {
		position: absolute;
		width: 1px;
		height: 1px;
		overflow: hidden;
		clip-path: inset(50%);
		white-space: nowrap;
	}
</style>
