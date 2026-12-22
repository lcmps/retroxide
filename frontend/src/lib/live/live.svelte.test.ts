import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

vi.mock('$app/env', () => ({ browser: true }));

import { everyWhileVisible } from './live';

/** A server side of the event stream the test writes to. */
class FakeStream {
	readonly url: string;
	#controller!: ReadableStreamDefaultController<Uint8Array>;
	readonly body = new ReadableStream<Uint8Array>({ start: (controller) => void (this.#controller = controller) });
	constructor(url: string, signal?: AbortSignal | null) {
		this.url = url;
		signal?.addEventListener('abort', () => {
			try {
				this.#controller.error(new DOMException('aborted', 'AbortError'));
			} catch {
				// Already ended.
			}
		});
	}
	send(text: string) {
		this.#controller.enqueue(new TextEncoder().encode(text));
	}
	end() {
		this.#controller.close();
	}
}

let streams: FakeStream[];

async function load() {
	vi.resetModules();
	return import('./live');
}

/** Lets the stream's reads and the watchers' calls run. */
const settle = () => vi.advanceTimersByTimeAsync(0);

describe('live updates', () => {
	beforeEach(() => {
		vi.useFakeTimers();
		streams = [];
		const empty = { getItem: () => null, setItem: () => {}, removeItem: () => {} };
		vi.stubGlobal('sessionStorage', empty);
		vi.stubGlobal('localStorage', empty);
		vi.stubGlobal(
			'fetch',
			vi.fn<typeof fetch>(async (input, init) => {
				const stream = new FakeStream(String(input), init?.signal);
				streams.push(stream);
				return new Response(stream.body, { headers: { 'Content-Type': 'text/event-stream' } });
			})
		);
	});
	afterEach(() => {
		vi.useRealTimers();
		vi.unstubAllGlobals();
	});

	it('shares one stream for every watcher and calls those whose topic changed', async () => {
		const { watch, topics } = await load();
		const jobs = vi.fn();
		const file = vi.fn();
		const stopJobs = watch([topics.jobs], jobs, { fallbackMs: 2000 });
		const stopFile = watch([topics.file('rf_1')], file, { fallbackMs: 2000 });
		await settle();
		expect(streams).toHaveLength(1);
		expect(decodeURIComponent(streams[0].url)).toContain('/events?topics=file:rf_1,jobs');

		streams[0].send('event: ready\ndata: {}\n\n');
		await settle();
		jobs.mockClear();
		file.mockClear();

		streams[0].send(': ping\n\nevent: change\ndata: {"topics":["jobs"]}\n\n');
		await settle();
		expect(jobs).toHaveBeenCalledTimes(1);
		expect(file).not.toHaveBeenCalled();

		// No polling while the stream is up.
		await vi.advanceTimersByTimeAsync(10_000);
		expect(jobs).toHaveBeenCalledTimes(1);

		stopFile();
		await settle();
		expect(streams).toHaveLength(2);
		expect(decodeURIComponent(streams[1].url)).toContain('/events?topics=jobs');
		stopJobs();
	});

	it('polls while the stream is down and reads again once it is back', async () => {
		const { watch, topics } = await load();
		const onchange = vi.fn();
		const stop = watch([topics.storage], onchange, { fallbackMs: 2000 });
		await settle();
		streams[0].send('event: ready\ndata: {}\n\n');
		await settle();
		onchange.mockClear();

		streams[0].end();
		await settle();
		await vi.advanceTimersByTimeAsync(999);
		expect(onchange).not.toHaveBeenCalled();
		await vi.advanceTimersByTimeAsync(2000);
		// Reconnected after a second, but not yet ready: the fallback polls in the meantime.
		expect(streams).toHaveLength(2);
		expect(onchange).toHaveBeenCalledTimes(1);

		streams[1].send('event: ready\ndata: {}\n\n');
		await settle();
		expect(onchange).toHaveBeenCalledTimes(2);
		await vi.advanceTimersByTimeAsync(10_000);
		expect(onchange).toHaveBeenCalledTimes(2);
		stop();
	});

	it('keeps changes within the gap to one call after it', async () => {
		const { watch, topics } = await load();
		const onchange = vi.fn();
		const stop = watch([topics.jobs], onchange, { fallbackMs: 2000, gapMs: 1000 });
		await settle();
		streams[0].send('event: ready\ndata: {}\n\n');
		await settle();
		expect(onchange).toHaveBeenCalledTimes(1);
		for (let i = 0; i < 3; i++) streams[0].send('event: change\ndata: {"topics":["jobs"]}\n\n');
		await settle();
		expect(onchange).toHaveBeenCalledTimes(1);
		await vi.advanceTimersByTimeAsync(1000);
		expect(onchange).toHaveBeenCalledTimes(2);
		stop();
	});
});

describe('everyWhileVisible', () => {
	afterEach(() => {
		vi.useRealTimers();
		vi.restoreAllMocks();
	});

	function setVisibility(state: DocumentVisibilityState) {
		vi.spyOn(document, 'visibilityState', 'get').mockReturnValue(state);
		document.dispatchEvent(new Event('visibilitychange'));
	}

	it('stops while hidden, catches up when shown, and stops for good when told', () => {
		vi.useFakeTimers();
		const tick = vi.fn();
		const stop = everyWhileVisible(tick, 2000);
		vi.advanceTimersByTime(4000);
		expect(tick).toHaveBeenCalledTimes(2);
		setVisibility('hidden');
		vi.advanceTimersByTime(10_000);
		expect(tick).toHaveBeenCalledTimes(2);
		setVisibility('visible');
		expect(tick).toHaveBeenCalledTimes(3);
		vi.advanceTimersByTime(2000);
		expect(tick).toHaveBeenCalledTimes(4);
		stop();
		vi.advanceTimersByTime(10_000);
		setVisibility('visible');
		expect(tick).toHaveBeenCalledTimes(4);
	});
});
