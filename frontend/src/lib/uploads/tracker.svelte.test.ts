import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type { UploadState, UploadStatusResponse } from '#lib/api/types.js';
import type { Watch } from '#lib/live/live.js';
import { UploadTracker } from './tracker.svelte.js';

/** A stand-in for the event stream: the test says when the upload changed. */
function fakeWatch() {
	const watching = new Map<string, () => void>();
	const watch: Watch = (topics, onchange) => {
		for (const topic of topics) watching.set(topic, onchange);
		return () => {
			for (const topic of topics) watching.delete(topic);
		};
	};
	return { watch, watching, changed: (topic: string) => watching.get(topic)?.() };
}

const status = (state: UploadState, rom_id: string | null = null): UploadStatusResponse => ({
	upload_id: 'upl_1',
	status: state,
	rom_id,
	error: null,
	bios_id: null
});

describe('UploadTracker', () => {
	beforeEach(() => {
		vi.useFakeTimers();
	});

	afterEach(() => {
		vi.useRealTimers();
	});

	it('checks again whenever the upload changes, until it is final', async () => {
		const fetchStatus = vi
			.fn<(id: string) => Promise<UploadStatusResponse>>()
			.mockResolvedValueOnce(status('processing'))
			.mockResolvedValueOnce(status('completed', 'rom_1'));
		const live = fakeWatch();
		const tracker = new UploadTracker(fetchStatus, { intervalMs: 1_000, watch: live.watch });

		tracker.track(status('processing'));
		await vi.advanceTimersByTimeAsync(0);
		expect(fetchStatus).toHaveBeenCalledTimes(1);
		await vi.advanceTimersByTimeAsync(10_000);
		expect(fetchStatus).toHaveBeenCalledTimes(1);

		live.changed('upload:upl_1');
		await vi.advanceTimersByTimeAsync(0);
		expect(tracker.status).toEqual(status('completed', 'rom_1'));
		expect(live.watching.size).toBe(0);
	});

	it('does not poll an upload that is already final', async () => {
		const fetchStatus = vi.fn<(id: string) => Promise<UploadStatusResponse>>();
		const live = fakeWatch();
		new UploadTracker(fetchStatus, { watch: live.watch }).track(status('failed'));
		await vi.advanceTimersByTimeAsync(60_000);
		expect(fetchStatus).not.toHaveBeenCalled();
		expect(live.watching.size).toBe(0);
	});

	it('backs off exponentially after failures and recovers', async () => {
		const fetchStatus = vi
			.fn<(id: string) => Promise<UploadStatusResponse>>()
			.mockRejectedValueOnce(new Error('offline'))
			.mockRejectedValueOnce(new Error('offline'))
			.mockResolvedValueOnce(status('completed'));
		const tracker = new UploadTracker(fetchStatus, { intervalMs: 1_000, maxDelayMs: 1_500, watch: fakeWatch().watch });

		tracker.track(status('processing'));
		await vi.advanceTimersByTimeAsync(0);
		expect(tracker.failing).toBe(true);

		await vi.advanceTimersByTimeAsync(999);
		expect(fetchStatus).toHaveBeenCalledTimes(1);
		await vi.advanceTimersByTimeAsync(1);
		expect(fetchStatus).toHaveBeenCalledTimes(2);

		// The second retry would wait 2s but is capped at maxDelayMs.
		await vi.advanceTimersByTimeAsync(1_500);
		expect(fetchStatus).toHaveBeenCalledTimes(3);
		expect(tracker.failing).toBe(false);
		expect(tracker.status?.status).toBe('completed');
	});

	it('ignores responses that arrive after tracking stopped', async () => {
		let resolve: (value: UploadStatusResponse) => void = () => undefined;
		const fetchStatus = vi.fn(() => new Promise<UploadStatusResponse>((done) => (resolve = done)));
		const live = fakeWatch();
		const tracker = new UploadTracker(fetchStatus, { watch: live.watch });

		tracker.track(status('processing'));
		await vi.advanceTimersByTimeAsync(0);
		tracker.reset();
		expect(live.watching.size).toBe(0);
		resolve(status('completed'));
		await vi.advanceTimersByTimeAsync(0);

		expect(tracker.status).toBeNull();
	});
});
