import { goto } from '$app/navigation';
import { api, call, setUnauthorizedHandler, type AuthStatus, type Me } from '#lib/api/client.ts';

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
	| 'notification:read'
	| 'notification:manage'
	| 'image:read'
	| 'image:manage'
	| 'network:read'
	| 'network:manage'
	| 'volume:read'
	| 'volume:manage'
	| 'audit:read'
	| 'user:manage';

class SessionStore {
	/** Result of GET /auth/status; undefined until loaded. */
	status = $state<AuthStatus | undefined>();
	/** Signed-in user with permissions; undefined when signed out. */
	me = $state<Me | undefined>();

	#pending: Promise<void> | undefined;

	get user() {
		return this.me?.user;
	}

	can(permission: Permission): boolean {
		return this.me?.permissions.includes(permission) ?? false;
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
