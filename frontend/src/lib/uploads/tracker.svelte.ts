import type { UploadState, UploadStatusResponse } from '#lib/api/types.js';
import { topics, watch, type Watch } from '#lib/live/live.js';

export type FetchUploadStatus = (uploadId: string) => Promise<UploadStatusResponse>;

export type UploadTrackerOptions = {
	/** Delay between status checks while the server cannot say when the upload changes. */
	intervalMs?: number;
	/** Ceiling for the exponential backoff applied after failed checks. */
	maxDelayMs?: number;
	/** How the tracker hears that the upload changed; the shared event stream by default. */
	watch?: Watch;
};

export function isTerminalUploadState(state: UploadState): boolean {
	return state === 'completed' || state === 'failed';
}

/**
 * Follows an accepted upload until processing completes or fails, exposing the latest status
 * reactively. The status is read again whenever the server says the upload changed; failed
 * checks are retried with exponential backoff; superseded checks are ignored.
 */
export class UploadTracker {
	/** Latest known status, or null when nothing is being tracked. */
	status = $state<UploadStatusResponse | null>(null);
	/** Whether the most recent status check failed (a retry is scheduled). */
	failing = $state(false);

	readonly #fetchStatus: FetchUploadStatus;
	readonly #intervalMs: number;
	readonly #maxDelayMs: number;
	readonly #watch: Watch;
	#retry: ReturnType<typeof setTimeout> | undefined;
	#unwatch: (() => void) | undefined;
	#generation = 0;
	#failures = 0;

	constructor(fetchStatus: FetchUploadStatus, { intervalMs = 2_000, maxDelayMs = 30_000, watch: watchChanges = watch }: UploadTrackerOptions = {}) {
		this.#fetchStatus = fetchStatus;
		this.#intervalMs = intervalMs;
		this.#maxDelayMs = maxDelayMs;
		this.#watch = watchChanges;
	}

	/** Starts tracking from an upload's initial status, checking it now unless it is already final. */
	track(initial: UploadStatusResponse): void {
		this.stop();
		this.status = initial;
		if (isTerminalUploadState(initial.status)) {
			return;
		}
		const generation = this.#generation;
		this.#unwatch = this.#watch([topics.upload(initial.upload_id)], () => void this.#check(generation), { fallbackMs: this.#intervalMs });
		void this.#check(generation);
	}

	/** Stops following the upload and keeps the last known status. */
	stop(): void {
		this.#generation += 1;
		this.#failures = 0;
		this.failing = false;
		this.#unwatch?.();
		this.#unwatch = undefined;
		clearTimeout(this.#retry);
		this.#retry = undefined;
	}

	/** Stops following and forgets the tracked upload. */
	reset(): void {
		this.stop();
		this.status = null;
	}

	async #check(generation: number): Promise<void> {
		const uploadId = this.status?.upload_id;
		if (!uploadId || generation !== this.#generation) {
			return;
		}
		clearTimeout(this.#retry);
		this.#retry = undefined;
		try {
			const next = await this.#fetchStatus(uploadId);
			if (generation !== this.#generation) {
				return;
			}
			this.status = next;
			this.#failures = 0;
			this.failing = false;
			if (isTerminalUploadState(next.status)) {
				this.stop();
			}
		} catch {
			if (generation !== this.#generation) {
				return;
			}
			this.#failures += 1;
			this.failing = true;
			this.#retry = setTimeout(() => void this.#check(generation), Math.min(this.#intervalMs * 2 ** (this.#failures - 1), this.#maxDelayMs));
		}
	}
}
