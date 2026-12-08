/** Minimal asciicast v2 reader for the recording player. */

export interface CastHeader {
	width: number;
	height: number;
}

export type CastEvent =
	{ t: number; kind: 'o'; data: string } | { t: number; kind: 'r'; cols: number; rows: number };

export interface Cast {
	header: CastHeader;
	events: CastEvent[];
	duration: number;
}

/** Throws on a file that is not asciicast v2. Unknown event kinds are skipped. */
export function parseCast(text: string): Cast {
	const lines = text.split('\n');
	const first = JSON.parse(lines[0] ?? '');
	if (!first || first.version !== 2) throw new Error('not asciicast v2');
	const header: CastHeader = {
		width: Number(first.width) > 0 ? Number(first.width) : 80,
		height: Number(first.height) > 0 ? Number(first.height) : 24
	};
	const events: CastEvent[] = [];
	for (const line of lines.slice(1)) {
		if (!line.trim()) continue;
		let ev: unknown;
		try {
			ev = JSON.parse(line);
		} catch {
			continue; // A recording cut off mid-line (e.g. server stopped) keeps its valid part.
		}
		if (!Array.isArray(ev) || typeof ev[0] !== 'number' || typeof ev[2] !== 'string') continue;
		if (ev[1] === 'o') events.push({ t: ev[0], kind: 'o', data: ev[2] });
		else if (ev[1] === 'r') {
			const match = /^(\d+)x(\d+)$/.exec(ev[2]);
			if (match)
				events.push({ t: ev[0], kind: 'r', cols: Number(match[1]), rows: Number(match[2]) });
		}
	}
	return { header, events, duration: events.at(-1)?.t ?? 0 };
}

/** "1:05" or "1:02:03". */
export function formatClock(seconds: number): string {
	const s = Math.max(0, Math.floor(seconds));
	const h = Math.floor(s / 3600);
	const min = Math.floor((s % 3600) / 60);
	const sec = String(s % 60).padStart(2, '0');
	return h > 0 ? `${h}:${String(min).padStart(2, '0')}:${sec}` : `${min}:${sec}`;
}
