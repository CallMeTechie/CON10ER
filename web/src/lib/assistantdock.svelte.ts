/**
 * The assistant on every page (0.8.0): the dock next to the page with the tabs
 * "Assistent" and "Hilfe", the page context sent with each message and the
 * changes the assistant makes (for live updates and highlighting in the pages).
 */
import type { components } from './api/schema';
import { m } from '#lib/i18n.ts';

export type ContextItem = components['schemas']['AssistantContextItem'];
type PlanStep = components['schemas']['PlanStep'];
type PlanTarget = components['schemas']['PlanStepTarget'];

export type DockTab = 'assistant' | 'help';

export const DOCK_MIN = 360;
export const DOCK_MAX = 720;
export const DOCK_DEFAULT = 440;
/**
 * Room the page keeps next to the dock (main column including its padding, without
 * the sidebar). The dock pushes the page while this much room is left; it narrows
 * itself (down to DOCK_MIN) to keep it, and lies over the page when even that does
 * not fit. The width the person chose stays stored either way and comes back on a
 * wider window. With the sidebar (248 px) the dock pushes from 1368 px on: 1440 px
 * gets the dock at 432 px at most, 1920 px any width up to DOCK_MAX.
 */
export const PAGE_MIN = 760;
/** The sidebar is shown from Tailwind's md breakpoint on. */
const SIDEBAR = 248;
const SIDEBAR_FROM = 768;

interface Prefs {
	width?: number;
	open?: boolean;
	conversation?: string;
}

const prefsKey = (user: string) => `c10.assistantDock.${user}`;

function clampWidth(w: number): number {
	if (!Number.isFinite(w)) return DOCK_DEFAULT;
	return Math.round(Math.min(DOCK_MAX, Math.max(DOCK_MIN, w)));
}

class AssistantDock {
	open = $state(false);
	tab = $state<DockTab>('assistant');
	collapsed = $state(false);
	width = $state(DOCK_DEFAULT);
	/** Whether the dock lies over the page (too little room to push it, see PAGE_MIN). */
	overlay = $state(false);
	/** The conversation the dock continues on every page (one per user). */
	conversationId = $state('');
	/** Text put into the input by another part of the app (never sent without the user). */
	draft = $state('');
	/** Context chips the person removed on this page (by key). */
	removed = $state<string[]>([]);
	/** Objects a page adds to its context (e.g. the open tab of a stack). */
	pageItems = $state<ContextItem[]>([]);
	/** Whether the help tab was what opened the dock (then "?" closes it again). */
	openedForHelp = false;
	/** The user whose settings are loaded ('' = not yet). */
	user = $state('');

	/** Loads the remembered width, state and conversation of a user. */
	load(user: string) {
		if (!user || user === this.user || typeof localStorage === 'undefined') return;
		this.user = user;
		try {
			const p = JSON.parse(localStorage.getItem(prefsKey(user)) ?? '{}') as Prefs;
			this.width = clampWidth(p.width ?? DOCK_DEFAULT);
			this.conversationId = typeof p.conversation === 'string' ? p.conversation : '';
			this.open = p.open === true;
		} catch {
			this.width = DOCK_DEFAULT;
		}
		this.#apply();
	}

	#save() {
		if (!this.user || typeof localStorage === 'undefined') return;
		const p: Prefs = { width: this.width, open: this.open, conversation: this.conversationId };
		localStorage.setItem(prefsKey(this.user), JSON.stringify(p));
	}

	/**
	 * The width goes to a CSS variable (CSSOM, allowed by the CSP); whether the
	 * dock pushes the page or lies over it follows the rule at PAGE_MIN.
	 */
	#apply() {
		if (typeof document === 'undefined') return;
		const { width, overlay } = dockLayout(this.width, window.innerWidth);
		this.overlay = overlay;
		document.documentElement.style.setProperty('--dock-w', `${width}px`);
	}

	effectiveWidth(): number {
		if (typeof window === 'undefined') return this.width;
		return dockLayout(this.width, window.innerWidth).width;
	}

	/** Called on window resize. */
	relayout() {
		this.#apply();
	}

	setWidth(w: number) {
		this.width = clampWidth(w);
		this.#apply();
		this.#save();
	}

	setConversation(id: string) {
		if (id === this.conversationId) return;
		this.conversationId = id;
		this.#save();
	}

	show(tab: DockTab = 'assistant') {
		if (!this.open) this.openedForHelp = tab === 'help';
		this.tab = tab;
		this.open = true;
		this.collapsed = false;
		this.#apply();
		this.#save();
	}

	toggle() {
		if (this.open && !this.collapsed) this.close();
		else this.show('assistant');
	}

	close() {
		this.open = false;
		this.collapsed = false;
		this.openedForHelp = false;
		this.#save();
	}

	/** Puts a question into the input of the assistant tab. */
	ask(text: string) {
		this.draft = text.slice(0, 4000);
		this.show('assistant');
	}
}

/**
 * Width and mode of the dock for the chosen width and the window width: next to
 * the page while PAGE_MIN stays for it (narrowed down to DOCK_MIN if needed),
 * otherwise over the page at the chosen width.
 */
export function dockLayout(chosen: number, viewport: number): { width: number; overlay: boolean } {
	const w = clampWidth(chosen);
	const room = viewport - (viewport >= SIDEBAR_FROM ? SIDEBAR : 0) - PAGE_MIN;
	if (room >= w) return { width: w, overlay: false };
	if (room >= DOCK_MIN) return { width: Math.floor(room), overlay: false };
	return { width: Math.min(w, viewport), overlay: true };
}

export const assistantDock = new AssistantDock();

// ---- page context ----

const STACK_SECTIONS: Record<string, () => string> = {
	compose: () => 'compose.yaml',
	env: () => '.env',
	secrets: () => m.dock_ctx_secrets(),
	graph: () => m.dock_ctx_graph(),
	history: () => m.dock_ctx_history(),
	git: () => 'Git',
	domains: () => m.dock_ctx_domains()
};

/** Kind of page for the suggestions. */
export type PageKind =
	| 'stack'
	| 'stacks'
	| 'domains'
	| 'container'
	| 'containers'
	| 'volume'
	| 'tresor'
	| 'backups'
	| 'other';

export interface PageContext {
	kind: PageKind;
	items: ContextItem[];
}

const seg = (s: string | undefined) => (s ? decodeURIComponent(s) : '');

/**
 * Derives what the person looks at from the path, the query and the breadcrumb
 * trail (which carries the names the page loaded).
 */
export function pageContext(
	path: string,
	query: { get(name: string): string | null },
	crumbs: string[]
): PageContext {
	const parts = path.split('/').filter(Boolean);
	const last = crumbs.at(-1) ?? '';
	const name = crumbs[1] ?? '';
	const at = (kind: string, label: string, more: Partial<ContextItem> = {}): ContextItem => ({
		kind,
		label,
		path,
		...more
	});
	switch (parts[0]) {
		case 'stacks': {
			if (!parts[1]) return { kind: 'stacks', items: [at('stacks', m.dock_ctx_stack_list())] };
			const tab = query.get('tab') || 'compose';
			const section = (STACK_SECTIONS[tab] ?? STACK_SECTIONS['compose'])?.() ?? '';
			const stackName = name || seg(parts[1]);
			return {
				kind: 'stack',
				items: [
					at('stack', m.dock_ctx_stack({ name: stackName, section }), {
						id: seg(parts[1]),
						name: stackName,
						section: tab
					})
				]
			};
		}
		case 'domains':
			return {
				kind: 'domains',
				items: [at('domains', parts[1] ? `${m.px_nav()} · ${last}` : m.dock_ctx_domains_overview())]
			};
		case 'containers':
			if (parts[2])
				return {
					kind: 'container',
					items: [
						at('container', m.dock_ctx_container({ name: name || seg(parts[2]) }), {
							id: seg(parts[2]),
							environmentId: seg(parts[1]),
							name: name || seg(parts[2])
						})
					]
				};
			return { kind: 'containers', items: [at('containers', m.nav_containers())] };
		case 'volumes':
			if (parts[2])
				return {
					kind: 'volume',
					items: [
						at('volume', m.dock_ctx_volume({ name: seg(parts[2]) }), {
							id: seg(parts[2]),
							environmentId: seg(parts[1]),
							name: seg(parts[2])
						})
					]
				};
			break;
		case 'tresor':
			return { kind: 'tresor', items: [at('vault', crumbs.join(' · ') || m.dock_ctx_vault())] };
		case 'backups':
			return { kind: 'backups', items: [at('backups', crumbs.join(' · ') || m.nav_backups())] };
	}
	const label = crumbs.filter(Boolean).join(' · ');
	return { kind: 'other', items: label ? [at('page', label)] : [] };
}

/** Stable key of a context item (for removing it). */
export const contextKey = (c: ContextItem) => `${c.kind}:${c.id ?? c.label}`;

/** The object a plan step changes, as a context item. */
export function targetContext(t: PlanTarget): ContextItem | undefined {
	switch (t.kind) {
		case 'stack':
			return {
				kind: 'stack',
				id: t.id,
				name: t.name,
				label: m.dock_ctx_stack_short({ name: t.name ?? t.id }),
				path: t.href
			};
		case 'domain':
			return { kind: 'domain', id: t.id, label: t.name ?? t.id, path: t.href };
		default:
			return undefined;
	}
}

/** Suggestions for the kind of page (shown while no plan waits). */
export function suggestionsFor(kind: PageKind): string[] {
	switch (kind) {
		case 'stack':
			return [m.dock_sg_memory(), m.dock_sg_domain(), m.dock_sg_logs()];
		case 'stacks':
			return [m.dock_sg_not_running(), m.dock_sg_cleanup(), m.dock_sg_new_stack()];
		case 'domains':
			return [m.dock_sg_domain(), m.dock_sg_certs(), m.dock_sg_dns()];
		case 'container':
		case 'containers':
			return [m.dock_sg_logs(), m.dock_sg_why_stopped(), m.dock_sg_load()];
		case 'volume':
			return [m.dock_sg_volume_what(), m.dock_sg_volume_backup()];
		case 'tresor':
			return [m.dock_sg_vault_new(), m.dock_sg_vault_expiring()];
		case 'backups':
			return [m.dock_sg_backup_status(), m.dock_sg_backup_restore()];
		default:
			return [m.asst_suggest_down(), m.asst_suggest_scans(), m.asst_suggest_load()];
	}
}

// ---- changes the assistant makes ----

export interface AssistantChange {
	/** Increasing number; pages react to new ones. */
	seq: number;
	at: number;
	target: PlanTarget;
	step: PlanStep;
	approvalId: string;
	/** Set by "Zeig mir": the page should scroll to the change. */
	reveal?: boolean;
}

class AssistantChanges {
	last = $state<AssistantChange | undefined>();
	#seq = 0;

	emit(c: Omit<AssistantChange, 'seq' | 'at'>) {
		this.last = { ...c, seq: ++this.#seq, at: Date.now() };
	}
}

/** The last change of the assistant; pages refresh and highlight what it touched. */
export const assistantChanges = new AssistantChanges();

/** Whether a change touches the stack with this id (draft, deploy, secrets, domains). */
export function touchesStack(c: AssistantChange | undefined, stackId: string): boolean {
	if (!c || !stackId) return false;
	if (c.target.kind === 'stack') return c.target.id === stackId;
	const args = c.step.arguments as Record<string, unknown>;
	return args['stackId'] === stackId;
}

/** Lines (1-based, of the new text) a unified diff adds or changes. */
export function changedLines(diff: string | undefined): number[] {
	if (!diff) return [];
	const out: number[] = [];
	let line = 0;
	for (const l of diff.split('\n')) {
		const h = /^@@ -\d+(?:,\d+)? \+(\d+)(?:,\d+)? @@/.exec(l);
		if (h) {
			line = Number(h[1]);
			continue;
		}
		if (!line || l.startsWith('---') || l.startsWith('+++')) continue;
		if (l.startsWith('+')) out.push(line++);
		else if (l.startsWith('-')) continue;
		else line++;
	}
	return out;
}
