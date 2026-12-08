/**
 * Minimal ANSI SGR parser for log lines. Produces plain text segments with a colour
 * class; everything else (cursor movement, OSC, …) is dropped. Output is rendered as
 * text nodes only, never as HTML.
 */
export interface AnsiSegment {
	text: string;
	/** Index into the 16-colour palette (0–15), undefined for the default colour. */
	fg?: number;
	bold?: boolean;
}

// CSI sequences (ESC [ … final byte) and OSC sequences (ESC ] … BEL or ESC \).
const SEQUENCE = /\x1b\[([0-9;?]*)([@-~])|\x1b\][^\x07\x1b]*(?:\x07|\x1b\\)|\x1b[@-Z\\-_]/g;

export function parseAnsi(input: string): AnsiSegment[] {
	if (!input.includes('\x1b')) return [{ text: input }];
	const out: AnsiSegment[] = [];
	let fg: number | undefined;
	let bold = false;
	let last = 0;
	for (const match of input.matchAll(SEQUENCE)) {
		const index = match.index ?? 0;
		if (index > last) out.push({ text: input.slice(last, index), fg, bold });
		last = index + match[0].length;
		if (match[2] !== 'm') continue;
		const codes = (match[1] ?? '').split(';').map((c) => (c === '' ? 0 : Number(c)));
		for (let i = 0; i < codes.length; i++) {
			const code = codes[i] ?? 0;
			if (code === 0) {
				fg = undefined;
				bold = false;
			} else if (code === 1) bold = true;
			else if (code === 22) bold = false;
			else if (code >= 30 && code <= 37) fg = code - 30;
			else if (code >= 90 && code <= 97) fg = code - 90 + 8;
			else if (code === 39) fg = undefined;
			else if (code === 38 || code === 48) {
				// 256-colour / true-colour: skip parameters, map 256-colour basics.
				const mode = codes[i + 1];
				if (mode === 5) {
					const n = codes[i + 2] ?? 0;
					if (code === 38) fg = n < 16 ? n : undefined;
					i += 2;
				} else if (mode === 2) {
					i += 4;
				}
			}
		}
	}
	if (last < input.length) out.push({ text: input.slice(last), fg, bold });
	return out.filter((s) => s.text.length > 0);
}

/** Text without any escape sequences, for filtering and downloads. */
export function stripAnsi(input: string): string {
	return input.includes('\x1b') ? input.replace(SEQUENCE, '') : input;
}
