/** Same-origin WebSocket URL for an API path such as `/environments/x/...`. */
export function apiSocketUrl(
	path: string,
	query?: Record<string, string | number | undefined>
): string {
	const proto = window.location.protocol === 'https:' ? 'wss:' : 'ws:';
	const params = new URLSearchParams();
	for (const [k, v] of Object.entries(query ?? {})) {
		if (v !== undefined && v !== '') params.set(k, String(v));
	}
	const qs = params.toString();
	return `${proto}//${window.location.host}/api/v1${path}${qs ? `${path.includes('?') ? '&' : '?'}${qs}` : ''}`;
}

/** Path segment for a container below an environment. */
export function containerPath(envId: string, containerId: string): string {
	return `/environments/${encodeURIComponent(envId)}/containers/${encodeURIComponent(containerId)}`;
}

/** Path segment for the host terminal of an environment. */
export function hostShellPath(envId: string): string {
	return `/environments/${encodeURIComponent(envId)}/host-shell`;
}

/**
 * Errors before a WebSocket upgrade arrive as HTTP JSON, which a WebSocket cannot read.
 * After a failed connection, ask the same URL over HTTP to learn the reason.
 */
export async function explainSocketFailure(
	url: string
): Promise<{ message?: string; code?: string; status: number }> {
	try {
		const res = await fetch(url.replace(/^ws/, 'http'), { credentials: 'same-origin' });
		const body: unknown = await res.json().catch(() => undefined);
		if (body && typeof body === 'object' && 'message' in body) {
			const b = body as { message: unknown; code?: unknown };
			return {
				message: String(b.message),
				code: typeof b.code === 'string' ? b.code : undefined,
				status: res.status
			};
		}
		return { status: res.status };
	} catch {
		return { status: 0 };
	}
}
