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
	return `${proto}//${window.location.host}/api/v1${path}${qs ? `?${qs}` : ''}`;
}

/** Path segment for a container below an environment. */
export function containerPath(envId: string, containerId: string): string {
	return `/environments/${encodeURIComponent(envId)}/containers/${encodeURIComponent(containerId)}`;
}
