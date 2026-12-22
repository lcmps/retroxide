<script lang="ts" module>
	export type SelectItem<V extends string = string> = { value: V; label: string; disabled?: boolean };

	/** Lists longer than this can be narrowed by typing, unless searchable says otherwise. */
	export const SEARCH_FROM = 12;
</script>

<script lang="ts" generics="V extends string">
	import { Combobox, Select } from 'bits-ui';
	import { untrack, type Snippet } from 'svelte';
	import { useTranslate } from '#lib/i18n/helpers.js';
	import { i18n } from '#lib/i18n/store.svelte.js';

	type Props = {
		items: readonly SelectItem<V>[];
		value: V;
		/** Called with the value picked, after value changes. */
		onchange?: (value: V) => void;
		/** Shown while no item has the value. */
		placeholder?: string;
		/** Lets the list be narrowed by typing; by default, once it has more than SEARCH_FROM items. */
		searchable?: boolean;
		/** Called as the list opens, such as to refresh it. */
		onopen?: () => void;
		/** Shown in place of the arrow. */
		icon?: Snippet;
		disabled?: boolean;
		required?: boolean;
		name?: string;
		id?: string;
		class?: string;
		title?: string;
		'aria-label'?: string;
		'aria-describedby'?: string;
		'aria-invalid'?: boolean;
	};

	let {
		items,
		value = $bindable(),
		onchange,
		placeholder = '',
		searchable,
		onopen,
		icon,
		disabled = false,
		required = false,
		name,
		id,
		class: className = '',
		title,
		...aria
	}: Props = $props();

	const t = useTranslate(i18n);

	// bits-ui reads an empty value as nothing picked, but here it is often a real choice, such as
	// "Any region", so it travels under a stand-in.
	const EMPTY = '\u0000';
	const toInner = (outer: string) => (outer === '' ? EMPTY : outer);
	const toOuter = (inner: string) => (inner === EMPTY ? '' : inner) as V;

	const searching = $derived(searchable ?? items.length > SEARCH_FROM);

	const inner = $derived(items.map((item) => ({ ...item, value: toInner(item.value) })));
	const selected = $derived(items.find((item) => item.value === value));

	function pick(next: string) {
		if (next === '' || toOuter(next) === value) return;
		value = toOuter(next);
		onchange?.(value);
	}

	let search = $state('');
	let open = $state(false);
	// However the list opened, by the user or by typing, it may refresh; closed, it shows all.
	$effect(() => {
		if (open) untrack(() => onopen?.());
		else search = '';
	});
	const shown = $derived.by(() => {
		const query = search.trim().toLocaleLowerCase();
		if (!query || query === selected?.label.toLocaleLowerCase()) return inner;
		return inner.filter((item) => item.label.toLocaleLowerCase().includes(query));
	});
</script>

{#snippet chevron()}
	{#if icon}{@render icon()}{:else}<svg class="pixel-select__chevron" viewBox="0 0 10 6" width="10" height="6" aria-hidden="true"><path d="M0 0h10L5 6z" fill="currentColor" /></svg>{/if}
{/snippet}

{#snippet itemBody(label: string, picked: boolean)}
	<span class="pixel-select__label">{label}</span>
	{#if picked}<span class="pixel-select__check" aria-hidden="true">✓</span>{/if}
{/snippet}

{#if searching}
	<Combobox.Root
		type="single"
		value={toInner(value)}
		onValueChange={pick}
		items={inner}
		{disabled}
		{required}
		{name}
		bind:open
	>
		<div class={['pixel-select', 'pixel-select--search', className]}>
			<Combobox.Input
				{id}
				{title}
				{...aria}
				class="pixel-select__input"
				{placeholder}
				defaultValue={selected?.label ?? ''}
				oninput={(event) => {
					search = event.currentTarget.value;
					open = true;
				}}
				onfocus={(event) => event.currentTarget.select()}
				onclick={() => (open = true)}
			/>
			<Combobox.Trigger class="pixel-select__toggle" aria-label={t('common.select.showAll', 'Show every choice')}>
				{@render chevron()}
			</Combobox.Trigger>
		</div>
		<Combobox.Portal>
			<Combobox.Content class="pixel-select__content" sideOffset={4}>
				<Combobox.Viewport class="pixel-select__viewport">
					{#each shown as item (item.value)}
						<Combobox.Item class="pixel-select__item" value={item.value} label={item.label} disabled={item.disabled}>
							{#snippet children({ selected: picked })}{@render itemBody(item.label, picked)}{/snippet}
						</Combobox.Item>
					{:else}
						<p class="pixel-select__empty">{t('common.select.noMatch', 'Nothing matches')}</p>
					{/each}
				</Combobox.Viewport>
			</Combobox.Content>
		</Combobox.Portal>
	</Combobox.Root>
{:else}
	<Select.Root type="single" value={toInner(value)} onValueChange={pick} items={inner} {disabled} {required} {name} bind:open>
		<Select.Trigger {id} {title} {...aria} class={['pixel-select', 'pixel-select__trigger', className]}>
			<span class={['pixel-select__label', !selected && 'pixel-select__placeholder']}>{selected?.label ?? placeholder}</span>
			{@render chevron()}
		</Select.Trigger>
		<Select.Portal>
			<Select.Content class="pixel-select__content" sideOffset={4}>
				<Select.Viewport class="pixel-select__viewport">
					{#each inner as item (item.value)}
						<Select.Item class="pixel-select__item" value={item.value} label={item.label} disabled={item.disabled}>
							{#snippet children({ selected: picked })}{@render itemBody(item.label, picked)}{/snippet}
						</Select.Item>
					{/each}
				</Select.Viewport>
			</Select.Content>
		</Select.Portal>
	</Select.Root>
{/if}
