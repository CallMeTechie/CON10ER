/**
 * Text cut off with an ellipsis (Tailwind `truncate`, `text-overflow: ellipsis`) is
 * never cut silently (0.8.1): when the pointer or the focus reaches such an element
 * and its text does not fit, it gets the full text as its tooltip. Elements with a
 * title of their own keep it. Screen readers read the full text anyway.
 */
const AUTO = 'autoTitle';

function clipped(el: HTMLElement): HTMLElement | undefined {
	// The hovered element can be a child of the one that cuts the text.
	for (let n: HTMLElement | null = el, i = 0; n && i < 4; n = n.parentElement, i++) {
		if (n.title && !n.dataset[AUTO]) return undefined;
		if (getComputedStyle(n).textOverflow === 'ellipsis') return n;
	}
	return undefined;
}

function update(e: Event) {
	const t = e.target;
	if (!(t instanceof HTMLElement)) return;
	const el = clipped(t);
	if (!el) return;
	const text = (el.innerText || el.textContent || '').trim();
	if (el.scrollWidth > el.clientWidth + 1 && text) {
		el.title = text;
		el.dataset[AUTO] = '1';
	} else if (el.dataset[AUTO]) {
		el.removeAttribute('title');
		delete el.dataset[AUTO];
	}
}

/** Installs the tooltips for the whole document; returns the cleanup. */
export function installTruncationTitles(): () => void {
	document.addEventListener('pointerover', update, { passive: true });
	document.addEventListener('focusin', update);
	return () => {
		document.removeEventListener('pointerover', update);
		document.removeEventListener('focusin', update);
	};
}
