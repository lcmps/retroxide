import type { BulkResult, BulkSkipCode, RomSelection } from '#lib/api/types.js';

/** The library's search, platform and library, which "select all matching" stands for. */
export type LibraryFilter = { search?: string; platform?: string; library?: string };

/** The most ROMs one bulk action may cover; the server refuses more. */
export const MAX_BULK_ROMS = 5000;

/** Deleting more ROMs than this asks for the number to be typed. */
export const TYPED_DELETE_THRESHOLD = 20;

/**
 * Which ROMs of the library are selected: picked one by one, or every ROM the current search
 * matches less those unpicked. Picking with shift selects the range from the last pick.
 */
export class LibrarySelection {
	/** Whether the library is in selection mode, where a cover is picked rather than opened. */
	active = $state(false);
	/** Every ROM matching the search is selected, less `ids`. */
	allMatching = $state(false);
	/** Picked ROMs, or, when all matching are selected, the unpicked ones. */
	ids = $state<ReadonlySet<string>>(new Set());
	#anchor: number | null = null;

	has(id: string): boolean {
		return this.allMatching !== this.ids.has(id);
	}

	/**
	 * Picks or unpicks the ROM at index of order (the IDs as shown). With range, every ROM from
	 * the last one picked to this one is picked.
	 */
	toggle(order: readonly string[], index: number, range = false): void {
		const id = order[index];
		if (id === undefined) return;
		const next = new Set(this.ids);
		if (range && this.#anchor !== null) {
			const [from, to] = [Math.min(this.#anchor, index), Math.max(this.#anchor, index)];
			for (const each of order.slice(from, to + 1)) {
				// Picking is adding when picking one by one, and removing an exclusion otherwise.
				if (this.allMatching) next.delete(each);
				else next.add(each);
			}
		} else if (next.has(id)) {
			next.delete(id);
		} else {
			next.add(id);
		}
		this.ids = next;
		this.#anchor = index;
	}

	selectAllMatching(): void {
		this.allMatching = true;
		this.ids = new Set();
		this.#anchor = null;
	}

	clear(): void {
		this.allMatching = false;
		this.ids = new Set();
		this.#anchor = null;
	}

	enter(): void {
		this.active = true;
	}

	exit(): void {
		this.active = false;
		this.clear();
	}

	/** How many ROMs are selected, given how many match the search. */
	count(total: number | null): number {
		return this.allMatching ? Math.max((total ?? 0) - this.ids.size, 0) : this.ids.size;
	}

	/** The selection as the server takes it. */
	toSelection(filter: LibraryFilter): RomSelection {
		if (!this.allMatching) return { rom_ids: [...this.ids] };
		const cleaned: LibraryFilter = {};
		if (filter.search) cleaned.search = filter.search;
		if (filter.platform) cleaned.platform = filter.platform;
		if (filter.library) cleaned.library = filter.library;
		return this.ids.size > 0 ? { filter: cleaned, exclude: [...this.ids] } : { filter: cleaned };
	}
}

/** Counts a result's skipped ROMs by why they were skipped, most common first. */
export function skippedByReason(result: BulkResult): [BulkSkipCode, number][] {
	const counts = new Map<BulkSkipCode, number>();
	for (const { code } of result.skipped) counts.set(code, (counts.get(code) ?? 0) + 1);
	return [...counts].sort((a, b) => b[1] - a[1]);
}
