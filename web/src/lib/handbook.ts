/**
 * The integrated handbook: table of contents, articles and search from the server
 * (Markdown in docs/handbuch, rendered to sanitized HTML there), and the citations
 * the assistant writes as [hb:chapter/article#anchor].
 */
import type { components } from './api/schema';
import { api, call } from '#lib/api/client.ts';
import { meCloud } from '#lib/cloud.svelte.ts';
import { getLocale } from '#lib/i18n.ts';

type Schemas = components['schemas'];
export type HandbookIndex = Schemas['HandbookIndex'];
export type HandbookChapter = Schemas['HandbookChapter'];
export type HandbookArticle = Schemas['HandbookArticle'];
export type HandbookLink = Schemas['HandbookLink'];
export type HandbookSearchResult = Schemas['HandbookSearchResult'];
export type HandbookHit = Schemas['HandbookHit'];

/** Where the handbook's sources live online. */
export const handbookOnlineUrl = 'https://github.com/CallMeTechie/CON10ER/tree/main/docs';

export function handbookLang(): 'de' | 'en' {
	return getLocale() === 'en' ? 'en' : 'de';
}

/** Path of a handbook page for a reference chapter/article#anchor. */
export function handbookHref(ref: string): string {
	return `/handbook/${ref}`;
}

const indexCache = new Map<string, Promise<HandbookIndex>>();

/** Table of contents in the interface language (cached for the session). */
export function loadHandbookIndex(): Promise<HandbookIndex> {
	const lang = handbookLang();
	let p = indexCache.get(lang);
	if (!p) {
		p = call(api.GET('/handbook', { params: { query: { lang } } }));
		p.catch(() => indexCache.delete(lang));
		indexCache.set(lang, p);
	}
	return meCloud() ? p.then(forCustomers) : p;
}

/** About an installation or hosts of one's own: most customers of CON10ER Cloud have none. */
const SELF_HOSTED = new Set([
	'erste-schritte/ueberblick',
	'erste-schritte/installation',
	'erste-schritte/erste-anmeldung',
	'erste-schritte/erster-stack',
	'hosts/docker',
	'backups/con10er-datenbank',
	'domains/oberflaeche',
	'domains/eingang',
	'domains/edge',
	'domains/wildcard-zertifikate'
]);
const SELF_HOSTED_CHAPTERS = new Set([
	'hosts',
	'kubernetes',
	'swarm',
	'gatecontrol',
	'dns',
	'mandanten',
	'lizenz',
	'betrieb'
]);

/** The same handbook; what is about an installation or hosts of one's own comes last. */
function forCustomers(index: HandbookIndex): HandbookIndex {
	const last = <T extends { slug: string }>(list: T[], own: Set<string>) => [
		...list.filter((x) => !own.has(x.slug)),
		...list.filter((x) => own.has(x.slug))
	];
	return {
		...index,
		chapters: last(index.chapters, SELF_HOSTED_CHAPTERS).map((c) => ({
			...c,
			articles: last(c.articles, SELF_HOSTED)
		}))
	};
}

const articleCache = new Map<string, Promise<HandbookArticle>>();

/** One article (slug chapter/article) in the interface language. */
export function loadHandbookArticle(slug: string): Promise<HandbookArticle> {
	const lang = handbookLang();
	const key = `${lang}:${slug}`;
	let p = articleCache.get(key);
	if (!p) {
		const [chapter = '', article = ''] = slug.split('/');
		p = call(
			api.GET('/handbook/articles/{chapter}/{article}', {
				params: { path: { chapter, article }, query: { lang } }
			})
		);
		p.catch(() => articleCache.delete(key));
		articleCache.set(key, p);
	}
	return p;
}

export function searchHandbook(q: string, limit = 30): Promise<HandbookSearchResult> {
	return call(
		api.GET('/handbook/search', { params: { query: { q, lang: handbookLang(), limit } } })
	);
}

/** Splits chapter/article#anchor. */
export function splitRef(ref: string): { slug: string; anchor: string } {
	const [slug = '', anchor = ''] = ref.split('#');
	return { slug, anchor };
}

const citeRe = /\[hb:([a-z0-9-]+\/[a-z0-9-]+(?:#[a-z0-9-]+)?)\]/g;

/** References cited in a text, numbered in order of first appearance. */
export function citations(texts: string[]): string[] {
	const refs: string[] = [];
	for (const t of texts) {
		for (const match of t.matchAll(citeRe)) {
			const ref = match[1] ?? '';
			if (ref && !refs.includes(ref)) refs.push(ref);
		}
	}
	return refs;
}

export type CitePart = { kind: 'text'; text: string } | { kind: 'cite'; ref: string; n: number };

/** Splits a text at its citations; n is the position in refs (1-based). */
export function splitCitations(text: string, refs: string[]): CitePart[] {
	const parts: CitePart[] = [];
	let last = 0;
	for (const match of text.matchAll(citeRe)) {
		const at = match.index ?? 0;
		const before = text.slice(last, at);
		if (before) parts.push({ kind: 'text', text: before });
		const ref = match[1] ?? '';
		parts.push({ kind: 'cite', ref, n: refs.indexOf(ref) + 1 });
		last = at + match[0].length;
	}
	if (last < text.length) parts.push({ kind: 'text', text: text.slice(last) });
	return parts;
}

/** Copies the code of a code block when its copy button is pressed (event delegation). */
export async function handleCopyClick(e: MouseEvent, copied: string) {
	const btn = (e.target as HTMLElement | null)?.closest<HTMLButtonElement>('[data-hb-copy]');
	if (!btn) return;
	const code = btn.closest('.hb-code')?.querySelector('pre')?.textContent ?? '';
	try {
		await navigator.clipboard.writeText(code);
	} catch {
		const area = document.createElement('textarea');
		area.value = code;
		area.className = 'fixed -left-[9999px]';
		document.body.append(area);
		area.select();
		document.execCommand('copy');
		area.remove();
	}
	const label = btn.textContent;
	btn.textContent = copied;
	setTimeout(() => (btn.textContent = label), 1500);
}
