<script lang="ts">
	import { type DateValue, parseDate, today, getLocalTimeZone } from '@internationalized/date';
	import { DateRangePicker, Portal } from 'bits-ui';
	import { useTranslate } from '#lib/i18n/helpers.js';
	import { i18n } from '#lib/i18n/store.svelte.js';

	type Props = {
		label: string;
		/** The first and last days, as YYYY-MM-DD; either may be left open. */
		from?: string;
		to?: string;
		onchange: (from: string | undefined, to: string | undefined) => void;
	};

	let { label, from, to, onchange }: Props = $props();

	const t = useTranslate(i18n);
	const ENDS = ['start', 'end'] as const;

	function day(text: string | undefined): DateValue | undefined {
		if (!text) return undefined;
		try {
			return parseDate(text);
		} catch {
			return undefined;
		}
	}

	const value = $derived({ start: day(from), end: day(to) });
</script>

<DateRangePicker.Root
	{value}
	onValueChange={(range) => {
		const start = range?.start?.toString();
		const end = range?.end?.toString();
		if (start !== from || end !== to) onchange(start, end);
	}}
	locale={i18n.locale}
	maxValue={today(getLocalTimeZone())}
	weekdayFormat="short"
	fixedWeeks
>
	<DateRangePicker.Label class="pixel-dates__label">{label}</DateRangePicker.Label>
	<div class="pixel-dates">
		{#each ENDS as type (type)}
			<DateRangePicker.Input {type} class="pixel-dates__input">
				{#snippet children({ segments })}
					{#each segments as { part, value: text }, index (index)}
						<DateRangePicker.Segment {part} class="pixel-dates__segment">{text}</DateRangePicker.Segment>
					{/each}
				{/snippet}
			</DateRangePicker.Input>
			{#if type === 'start'}<span class="pixel-dates__dash" aria-hidden="true">–</span>{/if}
		{/each}
		<DateRangePicker.Trigger class="pixel-dates__trigger" aria-label={t('common.dates.pick', 'Pick the dates on a calendar')}>
			<svg viewBox="0 0 12 12" width="12" height="12" aria-hidden="true"><path d="M1 2h10v9H1zM1 4.5h10M3.5 0.5v3M8.5 0.5v3" fill="none" stroke="currentColor" stroke-width="1.2" /></svg>
		</DateRangePicker.Trigger>
	</div>
	<Portal>
		<DateRangePicker.Content class="pixel-calendar" sideOffset={6} collisionPadding={8}>
			<DateRangePicker.Calendar>
				{#snippet children({ months, weekdays })}
					<DateRangePicker.Header class="pixel-calendar__header">
						<DateRangePicker.PrevButton class="pixel-calendar__nav" aria-label={t('common.dates.previous', 'Previous month')}>‹</DateRangePicker.PrevButton>
						<DateRangePicker.Heading class="pixel-calendar__heading" />
						<DateRangePicker.NextButton class="pixel-calendar__nav" aria-label={t('common.dates.next', 'Next month')}>›</DateRangePicker.NextButton>
					</DateRangePicker.Header>
					{#each months as month (month.value.toString())}
						<DateRangePicker.Grid class="pixel-calendar__grid">
							<DateRangePicker.GridHead>
								<DateRangePicker.GridRow class="pixel-calendar__row">
									{#each weekdays as weekday, index (index)}
										<DateRangePicker.HeadCell class="pixel-calendar__weekday">{weekday}</DateRangePicker.HeadCell>
									{/each}
								</DateRangePicker.GridRow>
							</DateRangePicker.GridHead>
							<DateRangePicker.GridBody>
								{#each month.weeks as week, index (index)}
									<DateRangePicker.GridRow class="pixel-calendar__row">
										{#each week as date (date.toString())}
											<DateRangePicker.Cell {date} month={month.value} class="pixel-calendar__cell">
												<DateRangePicker.Day class="pixel-calendar__day">{date.day}</DateRangePicker.Day>
											</DateRangePicker.Cell>
										{/each}
									</DateRangePicker.GridRow>
								{/each}
							</DateRangePicker.GridBody>
						</DateRangePicker.Grid>
					{/each}
				{/snippet}
			</DateRangePicker.Calendar>
		</DateRangePicker.Content>
	</Portal>
</DateRangePicker.Root>
