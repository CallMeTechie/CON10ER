import { parseAnsi, stripAnsi, type AnsiSegment } from '#lib/ansi.ts';

export type LogStream = 'stdout' | 'stderr';
export type LogLevel = 'debug' | 'info' | 'warn' | 'error';

export interface LogLine {
	id: number;
	stream: LogStream;
	/** Raw RFC 3339 timestamp from Docker, if timestamps were requested. */
	ts?: string;
	/** Severity found in the line ("INFO …", "[error]", "level=warn"), if any. */
	level?: LogLevel;
	segments: AnsiSegment[];
	/** Plain text without escape sequences, lower-cased for filtering. */
	search: string;
}

const TIMESTAMP = /^(\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(?:\.\d+)?(?:Z|[+-]\d{2}:\d{2})) ?/;

let nextId = 1;

/** Parses one WebSocket message `{"stream":"stdout|stderr","line":"..."}`. */
export function parseLogMessage(data: string): LogLine | undefined {
	let msg: { stream?: unknown; line?: unknown };
	try {
		msg = JSON.parse(data);
	} catch {
		return undefined;
	}
	if (typeof msg.line !== 'string') return undefined;
	return makeLine(msg.stream === 'stderr' ? 'stderr' : 'stdout', msg.line);
}

const LEVELS: Record<string, LogLevel> = {
	trace: 'debug',
	debug: 'debug',
	dbg: 'debug',
	info: 'info',
	notice: 'info',
	warn: 'warn',
	warning: 'warn',
	err: 'error',
	error: 'error',
	fatal: 'error',
	crit: 'error',
	critical: 'error',
	panic: 'error'
};
/** A leading level word, optionally in brackets: "INFO ", "[warn] ", "ERROR: ". */
const LEADING_LEVEL = /^\[?([a-z]+)\]?:?(?:\s+|$)/i;
/** level=error or "level":"error" anywhere in the line. */
const KEYED_LEVEL = /\blevel"?\s*[=:]\s*"?([a-z]+)/i;

/**
 * Finds the line's severity. A leading level word is returned with the rest of
 * the line, so that the viewer can show it in its own column.
 */
export function detectLevel(body: string): { level?: LogLevel; rest: string } {
	const lead = LEADING_LEVEL.exec(body);
	const word = lead?.[1]?.toLowerCase();
	if (lead && word && LEVELS[word])
		return { level: LEVELS[word], rest: body.slice(lead[0].length) };
	const keyed = KEYED_LEVEL.exec(stripAnsi(body))?.[1]?.toLowerCase();
	return { level: keyed ? LEVELS[keyed] : undefined, rest: body };
}

export function makeLine(stream: LogStream, raw: string): LogLine {
	const text = raw.replace(/\r?\n$/, '');
	const match = TIMESTAMP.exec(text);
	const body = match ? text.slice(match[0].length) : text;
	const { level, rest } = detectLevel(body);
	return {
		id: nextId++,
		stream,
		ts: match?.[1],
		level,
		segments: parseAnsi(rest),
		search: stripAnsi(body).toLowerCase()
	};
}

/**
 * Splits a filter into level=… terms and free text: "level=error timeout"
 * keeps error lines that contain "timeout".
 */
export function parseLogFilter(filter: string): { levels: LogLevel[]; text: string } {
	const levels: LogLevel[] = [];
	const words: string[] = [];
	for (const w of filter.trim().toLowerCase().split(/\s+/)) {
		const lv = /^level[=:](\w+)$/.exec(w)?.[1];
		const mapped = lv ? LEVELS[lv] : undefined;
		if (mapped) levels.push(mapped);
		else if (w) words.push(w);
	}
	return { levels, text: words.join(' ') };
}

/**
 * Sortable key for a Docker timestamp: the fraction is padded to nanoseconds so that
 * plain string comparison orders timestamps correctly (Docker trims trailing zeros).
 */
export function timestampKey(ts: string): string {
	return ts.replace(/(?:\.(\d+))?(Z|[+-]\d{2}:\d{2})$/, (_, frac: string | undefined, zone) => {
		return `.${(frac ?? '').padEnd(9, '0')}${zone}`;
	});
}

/** "21:14:02.118" in local time. */
export function formatLogTime(ts: string | undefined): string {
	if (!ts) return '';
	const d = new Date(ts);
	if (Number.isNaN(d.getTime())) return '';
	const p = (n: number, l = 2) => String(n).padStart(l, '0');
	return `${p(d.getHours())}:${p(d.getMinutes())}:${p(d.getSeconds())}.${p(d.getMilliseconds(), 3)}`;
}

/** Foreground colours for the 16 ANSI colours, tuned for the dark log pane. */
export const ansiColorClass = [
	'text-[#64748b]', // black → slate so it stays visible
	'text-[#f87171]',
	'text-[#4ade80]',
	'text-[#fbbf24]',
	'text-[#60a5fa]',
	'text-[#c084fc]',
	'text-[#22d3ee]',
	'text-[#e2e8f0]',
	'text-[#94a3b8]',
	'text-[#fca5a5]',
	'text-[#86efac]',
	'text-[#fde68a]',
	'text-[#93c5fd]',
	'text-[#d8b4fe]',
	'text-[#67e8f9]',
	'text-white'
];

export function logStreamUrl(envId: string, containerId: string, since?: string): string {
	const proto = window.location.protocol === 'https:' ? 'wss:' : 'ws:';
	const params = new URLSearchParams({ tail: '200', timestamps: 'true' });
	if (since) params.set('since', since);
	return `${proto}//${window.location.host}/api/v1/environments/${encodeURIComponent(
		envId
	)}/containers/${encodeURIComponent(containerId)}/logs/stream?${params}`;
}
