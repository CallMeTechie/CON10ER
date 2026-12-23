import { goto } from '$app/navigation';
import {
	api,
	call,
	setMfaSetupRequiredHandler,
	setUnauthorizedHandler,
	type AuthStatus,
	type Me
} from '#lib/api/client.ts';
import { setTimeZone } from '#lib/i18n.ts';

/**
 * Personal settings (Einstellungen › Persönlich, 0.6.0): the only pages that work while a role
 * still demands a second factor.
 */
export function isPersonalPath(pathname: string): boolean {
	return (
		pathname.startsWith('/settings/') &&
		!pathname.startsWith('/settings/tenant') &&
		!pathname.startsWith('/settings/server')
	);
}

/**
 * Permissions the web interface checks. The server is the authority; the UI only hides
 * or disables actions the user lacks.
 */
export type Permission =
	| 'container:read'
	| 'container:start'
	| 'container:stop'
	| 'container:restart'
	| 'container:kill'
	| 'container:pause'
	| 'container:remove'
	| 'container:logs'
	| 'container:exec'
	| 'environment:read'
	| 'environment:manage'
	| 'stack:read'
	| 'stack:write'
	| 'stack:deploy'
	| 'stack:secrets.read'
	| 'git:read'
	| 'git:manage'
	| 'job:read'
	| 'job:manage'
	| 'scan:read'
	| 'scan:run'
	| 'backup:read'
	| 'backup:run'
	| 'backup:manage'
	| 'backup:restore'
	| 'backup:full-export'
	| 'backup:full-import'
	| 'notification:read'
	| 'notification:manage'
	| 'image:read'
	| 'image:manage'
	| 'network:read'
	| 'network:manage'
	| 'volume:read'
	| 'volume:manage'
	| 'file:read'
	| 'file:write'
	| 'audit:read'
	| 'audit:reveal'
	| 'user:manage'
	| 'role:manage'
	| 'token:manage'
	| 'settings:manage'
	| 'host:shell'
	| 'approval:decide'
	| 'assistant:use'
	| 'assistant:manage'
	| 'scan:policy'
	| 'scan:override'
	| 'scan:book'
	| 'registry:manage'
	| 'system:update'
	| 'swarm:read'
	| 'swarm:manage'
	| 'proxy:read'
	| 'proxy:manage'
	| 'dns:read'
	| 'dns:manage'
	| 'tenant:manage'
	| 'approval:manage'
	| 'monitoring:read'
	| 'monitoring:manage'
	| 'vault:read'
	| 'vault:manage'
	| 'support:viewas'
	| 'cloud:manage';

/**
 * Permissions that only read (0.6.0): in a borrowed view with "Nur ansehen" every other
 * permission counts as missing, so buttons that change something are disabled or hidden.
 * The server refuses those requests anyway.
 */
export function isReadPermission(p: string): boolean {
	return p.endsWith(':read') || p === 'container:logs';
}

/** How recent a second-factor confirmation must be for sensitive actions (server: 5 min). */
export const STEP_UP_WINDOW_MS = 5 * 60 * 1000;

class SessionStore {
	/** Result of GET /auth/status; undefined until loaded. */
	status = $state<AuthStatus | undefined>();
	/** Signed-in user with permissions; undefined when signed out. */
	me = $state<Me | undefined>();

	#pending: Promise<void> | undefined;

	get user() {
		return this.me?.user;
	}

	/** The borrowed view the session works in ("Ansicht übernehmen", 0.6.0). */
	get view() {
		return this.me?.view;
	}

	/** The vendor's remote support view (Fernsupport, 0.6.0). */
	get vendorView() {
		return this.me?.view?.kind === 'vendor' ? this.me.view : undefined;
	}

	/**
	 * Whether the assistant panel is there: for people with `assistant:use` outside a
	 * borrowed view, and in remote support as the vendor's own assistant (0.8.0).
	 */
	get canAssistant(): boolean {
		if (this.me?.view) return this.me.view.kind === 'vendor';
		return this.can('assistant:use');
	}

	/** In a borrowed view with "Nur ansehen". */
	get readOnlyView(): boolean {
		return this.me?.view?.mode === 'read';
	}

	can(permission: Permission): boolean {
		if (this.readOnlyView && !isReadPermission(permission)) return false;
		return this.me?.permissions.includes(permission) ?? false;
	}

	/** Whether any of the permissions is held globally. */
	canAny(permissions: Permission[]): boolean {
		return permissions.some((p) => this.can(p));
	}

	/** Permission for one environment: global or through an environment-scoped binding. */
	canEnv(permission: Permission, envId: string): boolean {
		if (this.readOnlyView && !isReadPermission(permission)) return false;
		return (
			this.can(permission) ||
			(this.me?.environmentPermissions?.[envId]?.includes(permission) ?? false)
		);
	}

	/** A role requires a second factor that is not set up yet; only account pages work. */
	/** An administrator set the first password: a new one is asked for first (0.10.0). */
	get passwordChangeRequired(): boolean {
		return (!this.view && this.me?.user.passwordChangeRequired) ?? false;
	}

	get mfaSetupRequired(): boolean {
		return this.me?.mfa?.setupRequired ?? false;
	}

	/**
	 * Whether the second factor was confirmed recently enough for a sensitive action.
	 * `marginMs` leaves room for the time the action itself takes.
	 */
	mfaFresh(marginMs = 20_000): boolean {
		const at = this.me?.mfa?.verifiedAt;
		if (!at) return false;
		return Date.now() - new Date(at).getTime() < STEP_UP_WINDOW_MS - marginMs;
	}

	/** Records a new second-factor confirmation of this session. */
	markVerified(at: string | undefined) {
		if (this.me?.mfa) this.me.mfa = { ...this.me.mfa, verifiedAt: at ?? new Date().toISOString() };
	}

	/**
	 * Loads status and, when signed in, the current user. Cached after the first call.
	 * Pass the `fetch` of a load function when calling from one.
	 */
	ensure(fetchFn?: typeof fetch): Promise<void> {
		this.#pending ??= this.refresh(fetchFn).catch((err) => {
			this.#pending = undefined;
			throw err;
		});
		return this.#pending;
	}

	async refresh(fetchFn?: typeof fetch): Promise<void> {
		const status = await call(api.GET('/auth/status', { fetch: fetchFn }));
		let me: Me | undefined;
		if (status.authenticated && !status.setupRequired) {
			me = await call(api.GET('/auth/me', { fetch: fetchFn }));
		}
		this.status = status;
		this.me = me;
		setTimeZone(me?.user.timezone);
		this.#pending = Promise.resolve();
	}

	/** Forget the local state, e.g. after the server answered 401. */
	clear() {
		this.me = undefined;
		this.status = this.status ? { ...this.status, authenticated: false } : undefined;
		this.#pending = undefined;
	}

	async logout() {
		try {
			await call(api.POST('/auth/logout'));
		} finally {
			this.clear();
			await goto('/login');
		}
	}
}

export const session = new SessionStore();

/** Login URL that returns to `path` afterwards. */
export function loginUrl(path: string): string {
	return path && path !== '/' && !path.startsWith('/login') && !path.startsWith('/setup')
		? `/login?next=${encodeURIComponent(path)}`
		: '/login';
}

/** Only allow same-app paths as redirect target after sign-in. */
/** Pages the server serves itself (the sign-in of CON10ER Edge): a full page load, not the SPA. */
export function serverPath(next: string): boolean {
	return next.startsWith('/edge/');
}

export function safeNext(next: string | null): string {
	if (!next || !next.startsWith('/') || next.startsWith('//') || next.startsWith('/\\')) return '/';
	return next;
}

setUnauthorizedHandler(() => {
	if (typeof window === 'undefined') return;
	const here = window.location.pathname + window.location.search;
	if (here.startsWith('/login') || here.startsWith('/setup')) return;
	session.clear();
	void goto(loginUrl(here));
});

setMfaSetupRequiredHandler(() => {
	if (typeof window === 'undefined') return;
	void session
		.refresh()
		.catch(() => undefined)
		.then(() => {
			if (!isPersonalPath(window.location.pathname)) void goto('/settings/security');
		});
});
