<script lang="ts">
	import { parseMarkdown, type Block, type Inline } from '#lib/markdown/parse.js';

	type Props = {
		source: string;
		/** The heading level a "#" heading becomes, so it falls below the page's own headings. */
		headingStart?: number;
		class?: string;
	};

	let { source, headingStart = 3, class: className = '' }: Props = $props();

	const blocks = $derived(parseMarkdown(source));
</script>

{#snippet inlines(nodes: Inline[])}
	{#each nodes as node, index (index)}
		{#if node.kind === 'text'}{node.text}{:else if node.kind === 'code'}<code>{node.text}</code
			>{:else if node.kind === 'break'}<br />{:else if node.kind === 'strong'}<strong
				>{@render inlines(node.children)}</strong
			>{:else if node.kind === 'em'}<em>{@render inlines(node.children)}</em>{:else if node.kind === 'del'}<del
				>{@render inlines(node.children)}</del
			>{:else if node.kind === 'link'}<a href={node.href} target="_blank" rel="noopener noreferrer nofollow"
				>{@render inlines(node.children)}</a
			>{/if}
	{/each}
{/snippet}

{#snippet blockList(nodes: Block[])}
	{#each nodes as block, index (index)}
		{#if block.kind === 'heading'}
			<svelte:element this={`h${Math.min(block.level + headingStart - 1, 6)}`}>{@render inlines(block.children)}</svelte:element>
		{:else if block.kind === 'paragraph'}
			<p>{@render inlines(block.children)}</p>
		{:else if block.kind === 'list' && block.ordered}
			<ol start={block.start === 1 ? undefined : block.start}>
				{#each block.items as item, n (n)}<li>{@render inlines(item)}</li>{/each}
			</ol>
		{:else if block.kind === 'list'}
			<ul>
				{#each block.items as item, n (n)}<li>{@render inlines(item)}</li>{/each}
			</ul>
		{:else if block.kind === 'quote'}
			<blockquote>{@render blockList(block.blocks)}</blockquote>
		{:else if block.kind === 'code'}
			<pre><code>{block.text}</code></pre>
		{:else if block.kind === 'rule'}
			<hr />
		{/if}
	{/each}
{/snippet}

<div class={['markdown', className]}>{@render blockList(blocks)}</div>

<style>
	.markdown {
		display: grid;
		gap: 0.75em;
		min-width: 0;
		overflow-wrap: anywhere;
	}

	.markdown :global(:is(h3, h4, h5, h6)) {
		margin: 0.5em 0 0;
		color: var(--pixel-text);
		font-size: 1.1em;
		line-height: 1.5;
	}

	.markdown :global(:is(p, ul, ol, blockquote, pre)) {
		margin: 0;
	}

	.markdown :global(:is(ul, ol)) {
		display: grid;
		gap: 0.35em;
		padding-left: 1.5em;
	}

	.markdown :global(blockquote) {
		display: grid;
		gap: 0.75em;
		padding-left: 1em;
		border-left: 2px solid var(--pixel-divider);
	}

	.markdown :global(:is(strong, h3, h4, h5, h6)) {
		color: var(--pixel-text);
	}

	.markdown :global(code) {
		font-family: ui-monospace, monospace;
		font-size: 0.95em;
	}

	.markdown :global(pre) {
		padding: 0.75em;
		border-radius: 0.4rem;
		background: var(--pixel-field);
		overflow-x: auto;
		white-space: pre;
		overflow-wrap: normal;
	}

	.markdown :global(a) {
		color: var(--pixel-focus);
		text-decoration: underline;
		text-underline-offset: 0.25em;
	}

	.markdown :global(hr) {
		width: 100%;
		margin: 0.25em 0;
		border: 0;
		border-top: 2px solid var(--pixel-divider);
	}
</style>
