import { listRoms, type RomListFilters } from '#lib/api/client.js';
import type { RomListResponse, RomSummary } from '#lib/api/types.js';

/** The most ROMs the server lists in one page. */
const MAX_PAGE = 100;
/** refresh() reads at most this many ROMs again; those loaded past it stay as they were. */
const MAX_REFRESH = 300;

export type FetchRomPage = (limit: number, cursor: string | undefined, filters: RomListFilters) => Promise<RomListResponse>;

/**
 * Loads the ROM catalog one page at a time for infinite scrolling. Changing filters with reset()
 * starts over; responses to superseded filters are ignored.
 */
export class RomPager {
	items = $state<RomSummary[]>([]);
	loading = $state(false);
	/** Whether the server reported no further pages. */
	exhausted = $state(false);
	error = $state<unknown>(null);
	/** How many ROMs match the filters, from the first page; null until it arrives. */
	total = $state<number | null>(null);

	readonly #fetchPage: FetchRomPage;
	readonly #pageSize: number;
	#filters: RomListFilters = {};
	#cursor: string | undefined;
	#generation = 0;

	constructor(fetchPage: FetchRomPage = listRoms, pageSize = 60) {
		this.#fetchPage = fetchPage;
		this.#pageSize = pageSize;
	}

	/** Discards loaded items and loads the first page for filters. */
	reset(filters: RomListFilters = {}): Promise<void> {
		this.#generation += 1;
		this.#filters = filters;
		this.#cursor = undefined;
		this.items = [];
		this.total = null;
		this.exhausted = false;
		this.error = null;
		this.loading = false;
		return this.loadMore();
	}

	/** Drops ROMs deleted since they loaded, and counts them out of the total. */
	remove(ids: Iterable<string>): void {
		const gone = new Set(ids);
		const kept = this.items.filter((rom) => !gone.has(rom.rom_id));
		if (this.total !== null) this.total = Math.max(this.total - (this.items.length - kept.length), 0);
		this.items = kept;
	}

	/**
	 * Reads the loaded ROMs again in place, so ROMs added or changed since show without losing
	 * the reader's place. Loading more meanwhile waits for it.
	 */
	async refresh(): Promise<void> {
		if (this.error || this.total === null) {
			return;
		}
		const generation = ++this.#generation;
		const loaded = this.items;
		const want = Math.min(Math.max(loaded.length, this.#pageSize), MAX_REFRESH);
		const fresh: RomSummary[] = [];
		let cursor: string | undefined;
		let total = this.total;
		try {
			do {
				const page = await this.#fetchPage(Math.min(want - fresh.length, MAX_PAGE), cursor, this.#filters);
				if (generation !== this.#generation) return;
				if (cursor === undefined && typeof page.total === 'number') total = page.total;
				fresh.push(...page.item);
				cursor = page.next_cursor ?? undefined;
			} while (cursor && fresh.length < want);
		} catch {
			// The list stays as it was; the next change tries again.
			if (generation === this.#generation) this.loading = false;
			return;
		}
		this.total = total;
		if (loaded.length > fresh.length && cursor) {
			// Past what was read again, the rest stays, less any ROM now listed earlier.
			const seen = new Set(fresh.map((rom) => rom.rom_id));
			this.items = [...fresh, ...loaded.slice(fresh.length).filter((rom) => !seen.has(rom.rom_id))];
		} else {
			this.items = fresh;
			this.#cursor = cursor;
			this.exhausted = !cursor;
		}
		this.loading = false;
	}

	/** Appends the next page; no-op while loading, after an error, or once exhausted. */
	async loadMore(): Promise<void> {
		if (this.loading || this.exhausted || this.error) {
			return;
		}
		const generation = this.#generation;
		this.loading = true;
		try {
			const page = await this.#fetchPage(this.#pageSize, this.#cursor, this.#filters);
			if (generation !== this.#generation) {
				return;
			}
			if (this.#cursor === undefined && typeof page.total === 'number') this.total = page.total;
			this.items = [...this.items, ...page.item];
			this.#cursor = page.next_cursor ?? undefined;
			this.exhausted = !page.next_cursor;
		} catch (error) {
			if (generation === this.#generation) {
				this.error = error;
			}
		} finally {
			if (generation === this.#generation) {
				this.loading = false;
			}
		}
	}
}
