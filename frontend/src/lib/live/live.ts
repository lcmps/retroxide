/**
 * Tells pages that something they show has changed, so they read it again instead of asking
 * every few seconds. The server sends the names of what changed over one shared event stream
 * (GET /events); a page reads the data itself, through the API. While the stream is down, each
 * page falls back to asking on its own interval, and reads once more when the stream is back.
 */
import { requestResponse } from '#lib/api/http.js';
import type { LiveNotice } from '#lib/api/types.js';

/** The topics a page can watch; jobs, storage and DATs are the administrators'. */
export const topics = {
	jobs: 'jobs',
	storage: 'storage',
	dats: 'dats',
	/** The library: a ROM was added from an upload, got its metadata, was checked or compressed. */
	roms: 'roms',
	/** One ROM: its metadata and its files. */
	rom: (romId: string) => `rom:${romId}`,
	/** One ROM file: its compression, its CHD correction and its checks. */
	file: (romFileId: string) => `file:${romFileId}`,
	/** One upload being processed. */
	upload: (uploadId: string) => `upload:${uploadId}`
} as const;

export type WatchOptions = {
	/**
	 * While the stream is down, onchange is called this often instead (only while the page is
	 * visible). Without it, onchange waits for the stream to be back.
	 */
	fallbackMs?: number;
	/** The least time between two calls of onchange; changes in between make one call after it. */
	gapMs?: number;
};

/** Calls onchange whenever one of topics changes; returns a function that stops watching. */
export type Watch = (watched: readonly string[], onchange: () => void, options: WatchOptions) => () => void;

const RETRY_MIN_MS = 1_000;
const RETRY_MAX_MS = 30_000;

type Watcher = {
	topics: ReadonlySet<string>;
	call: () => void;
	fallbackMs: number | undefined;
	/** Whether this watcher was watching when the stream (re)opened, so it heard everything since. */
	current: boolean;
	stopFallback: (() => void) | null;
};

const watchers = new Set<Watcher>();
let stream: AbortController | null = null;
let streamKey = '';
let connected = false;
let failures = 0;
let retryTimer: ReturnType<typeof setTimeout> | undefined;
let syncQueued = false;

/** Calls call at most once every gapMs, the last request after the gap. */
function throttle(call: () => void, gapMs: number): { run: () => void; stop: () => void } {
	if (gapMs <= 0) return { run: call, stop: () => {} };
	let last = 0;
	let timer: ReturnType<typeof setTimeout> | undefined;
	return {
		run() {
			if (timer !== undefined) return;
			const wait = last + gapMs - Date.now();
			if (wait <= 0) {
				last = Date.now();
				call();
				return;
			}
			timer = setTimeout(() => {
				timer = undefined;
				last = Date.now();
				call();
			}, wait);
		},
		stop() {
			clearTimeout(timer);
			timer = undefined;
		}
	};
}

/** Calls tick every interval while the page is visible, and once as soon as it is visible again. */
export function everyWhileVisible(tick: () => void, interval: number): () => void {
	let timer: ReturnType<typeof setInterval> | null = null;
	const start = () => {
		if (timer === null) timer = setInterval(tick, interval);
	};
	const stop = () => {
		if (timer !== null) clearInterval(timer);
		timer = null;
	};
	const onVisibility = () => {
		if (document.visibilityState === 'visible') {
			tick();
			start();
		} else {
			stop();
		}
	};
	if (document.visibilityState === 'visible') start();
	document.addEventListener('visibilitychange', onVisibility);
	return () => {
		stop();
		document.removeEventListener('visibilitychange', onVisibility);
	};
}

function startFallback(watcher: Watcher): void {
	watcher.current = false;
	if (watcher.fallbackMs) watcher.stopFallback ??= everyWhileVisible(watcher.call, watcher.fallbackMs);
}

function stopFallback(watcher: Watcher): void {
	watcher.stopFallback?.();
	watcher.stopFallback = null;
}

export const watch: Watch = (watched, onchange, { fallbackMs, gapMs = 0 }) => {
	const gap = throttle(onchange, gapMs);
	const watcher: Watcher = { topics: new Set(watched), call: gap.run, fallbackMs, current: false, stopFallback: null };
	watchers.add(watcher);
	if (!connected) startFallback(watcher);
	queueSync();
	return () => {
		watchers.delete(watcher);
		stopFallback(watcher);
		gap.stop();
		queueSync();
	};
};

/** Opens, reopens or closes the stream once the watchers settle, for the topics they watch. */
function queueSync(): void {
	if (syncQueued) return;
	syncQueued = true;
	queueMicrotask(() => {
		syncQueued = false;
		sync();
	});
}

function sync(): void {
	const key = [...new Set([...watchers].flatMap((watcher) => [...watcher.topics]))].sort().join(',');
	if (key === streamKey && (stream || retryTimer !== undefined)) {
		// A watcher that joined the open stream hears everything from now on.
		if (connected) for (const watcher of watchers) watcher.current = true;
		return;
	}
	close();
	streamKey = key;
	if (key) void open(key);
}

function close(): void {
	clearTimeout(retryTimer);
	retryTimer = undefined;
	stream?.abort();
	stream = null;
	disconnected();
}

function disconnected(): void {
	connected = false;
	for (const watcher of watchers) startFallback(watcher);
}

async function open(key: string): Promise<void> {
	const controller = new AbortController();
	stream = controller;
	try {
		const response = await requestResponse(`/events?topics=${encodeURIComponent(key)}`, {
			withAuth: true,
			signal: controller.signal,
			headers: { Accept: 'text/event-stream' }
		});
		if (!response.body) throw new Error('the event stream has no body');
		await read(response.body, controller);
	} catch {
		// Ended or failed: retried below, unless it was closed on purpose.
	}
	if (stream !== controller) return;
	stream = null;
	disconnected();
	failures += 1;
	retryTimer = setTimeout(() => {
		retryTimer = undefined;
		if (streamKey === key) void open(key);
	}, Math.min(RETRY_MIN_MS * 2 ** (failures - 1), RETRY_MAX_MS));
}

async function read(body: ReadableStream<Uint8Array>, controller: AbortController): Promise<void> {
	const reader = body.getReader();
	const decoder = new TextDecoder();
	let buffered = '';
	try {
		while (stream === controller) {
			const { value, done } = await reader.read();
			if (done) return;
			buffered += decoder.decode(value, { stream: true }).replaceAll('\r\n', '\n');
			let end: number;
			while ((end = buffered.indexOf('\n\n')) >= 0) {
				handle(buffered.slice(0, end));
				buffered = buffered.slice(end + 2);
			}
		}
	} finally {
		reader.releaseLock();
	}
}

/** Acts on one event of the stream. */
function handle(block: string): void {
	let event = 'message';
	let data = '';
	for (const line of block.split('\n')) {
		if (line.startsWith('event:')) event = line.slice(6).trim();
		else if (line.startsWith('data:')) data += line.slice(5).trim();
	}
	if (event === 'ready') {
		connected = true;
		failures = 0;
		for (const watcher of watchers) {
			stopFallback(watcher);
			// A watcher that was not watching through the gap may have missed a change.
			if (!watcher.current) watcher.call();
			watcher.current = true;
		}
		return;
	}
	if (event !== 'change') return;
	let changed: string[];
	try {
		changed = (JSON.parse(data) as LiveNotice).topics;
	} catch {
		return;
	}
	for (const watcher of watchers) {
		if (changed.some((topic) => watcher.topics.has(topic))) watcher.call();
	}
}
