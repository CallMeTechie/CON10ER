/**
 * xterm.js set-up shared by the live terminal and the recording player.
 *
 * CSP note: the app's policy (`style-src 'self'`) blocks the <style> elements xterm's
 * DOM renderer injects. We therefore load the WebGL renderer before `open()`, so the
 * DOM renderer is never created. If WebGL is unavailable xterm falls back to the DOM
 * renderer; terminal.css then provides the styles it would have injected (16-colour
 * palette, cursor, selection). The core's scrollbar <style> stays blocked; terminal.css
 * styles the scrollbar instead.
 */
import type { ITheme, Terminal } from '@xterm/xterm';
import type { FitAddon } from '@xterm/addon-fit';
import '@xterm/xterm/css/xterm.css';
import './terminal.css';

/** Keep in sync with terminal.css. */
export const terminalTheme: ITheme = {
	background: '#0b1220',
	foreground: '#cbd5e1',
	cursor: '#22c1f1',
	cursorAccent: '#0b1220',
	selectionBackground: '#2a4a86',
	black: '#1e293b',
	red: '#f87171',
	green: '#4ade80',
	yellow: '#fbbf24',
	blue: '#60a5fa',
	magenta: '#c084fc',
	cyan: '#22d3ee',
	white: '#e2e8f0',
	brightBlack: '#64748b',
	brightRed: '#fca5a5',
	brightGreen: '#86efac',
	brightYellow: '#fde68a',
	brightBlue: '#93c5fd',
	brightMagenta: '#d8b4fe',
	brightCyan: '#67e8f9',
	brightWhite: '#ffffff'
};

export interface TerminalHandle {
	term: Terminal;
	fit: FitAddon;
	/** Whether the WebGL renderer is active (false: DOM fallback). */
	webgl: boolean;
	dispose(): void;
}

/** Creates a terminal in `host`. The xterm code is loaded on first use. */
export async function createTerminal(
	host: HTMLElement,
	options: { readOnly?: boolean; label?: string } = {}
): Promise<TerminalHandle> {
	const [{ Terminal }, { FitAddon }, { WebglAddon }] = await Promise.all([
		import('@xterm/xterm'),
		import('@xterm/addon-fit'),
		import('@xterm/addon-webgl')
	]);
	const term = new Terminal({
		theme: terminalTheme,
		fontFamily: "'JetBrains Mono', ui-monospace, monospace",
		fontSize: 13,
		lineHeight: 1.15,
		cursorBlink: !options.readOnly,
		disableStdin: !!options.readOnly,
		scrollback: 5000,
		screenReaderMode: false
	});
	const fit = new FitAddon();
	term.loadAddon(fit);

	let webgl = false;
	try {
		const gl = new WebglAddon();
		// Loaded before open(): xterm then never creates the DOM renderer.
		term.loadAddon(gl);
		gl.onContextLoss(() => gl.dispose());
		webgl = true;
	} catch {
		webgl = false;
	}

	host.classList.add('c10-term');
	term.open(host);
	if (options.label) term.textarea?.setAttribute('aria-label', options.label);
	// Fonts may still be loading; measure again once they are ready.
	void document.fonts?.ready.then(() => {
		try {
			fit.fit();
		} catch {
			// Terminal already disposed.
		}
	});
	try {
		fit.fit();
	} catch {
		// Host not laid out yet.
	}
	return {
		term,
		fit,
		webgl,
		dispose: () => term.dispose()
	};
}
